package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	sancho "github.com/nomukaiki/sancho-observer/sdk/go"

	"github.com/nomukaiki/prova-observer/pkg/monitoring"
)

// Sancho monitoring per team (ADR 0042): a team whose admins connected Sancho in Settings
// gets its MCP usage reported to its own Sancho server, by a Sancho client of its own. The
// connection is read from the API (monitoring.ConfigPath) and kept for teamConfigTTL, so
// turning it on or off takes effect within that time.

const teamConfigTTL = 30 * time.Second

type teamMonitor struct {
	cfg     monitoring.Config // zero: off
	client  *sancho.Client
	fetched time.Time
}

type teamMonitors struct {
	mu    sync.Mutex
	teams map[string]*teamMonitor
}

// teamClient returns the Sancho client of the team behind a request, or nil when the team
// does not monitor. Errors never fail the request: the team is treated as not monitoring
// until the next check.
func (s *Server) teamClient(ctx context.Context, origin, team string) *sancho.Client {
	if team == "" || s.o.DisableTeamMonitoring {
		return nil
	}
	s.monitors.mu.Lock()
	tm := s.monitors.teams[team]
	s.monitors.mu.Unlock()
	if tm != nil && time.Since(tm.fetched) < teamConfigTTL {
		return tm.client
	}
	cfg, err := s.fetchTeamConfig(ctx, origin, team)
	if err != nil {
		s.log.Warn("sancho monitoring: reading the team's connection", "team", team, "err", err)
		if tm != nil {
			return tm.client // keep what the team had until the API answers again
		}
		return nil
	}
	s.monitors.mu.Lock()
	defer s.monitors.mu.Unlock()
	if s.monitors.teams == nil {
		s.monitors.teams = map[string]*teamMonitor{}
	}
	cur := s.monitors.teams[team]
	if cur != nil && cur.cfg == cfg {
		cur.fetched = time.Now()
		return cur.client
	}
	if cur != nil && cur.client != nil {
		go shutdown(cur.client)
	}
	next := &teamMonitor{cfg: cfg, fetched: time.Now()}
	if cfg.Token != "" {
		next.client = s.newTeamClient(cfg)
	}
	s.monitors.teams[team] = next
	return next.client
}

func (s *Server) newTeamClient(cfg monitoring.Config) *sancho.Client {
	hc := s.o.TeamMonitoringHTTP
	if hc == nil {
		hc = monitoring.PublicOnlyClient(10 * time.Second)
	}
	// Every option is set explicitly so the operator's SANCHO_* environment never leaks
	// into a team's client (the SDK falls back to it for empty options).
	return sancho.NewClient(&sancho.Options{
		Token:           cfg.Token,
		Endpoint:        cfg.Endpoint,
		ServerName:      "prova",
		ServerVersion:   s.o.Version,
		CapturePayloads: sancho.Bool(false), // evidence may be sensitive: never send arguments or results
		Debug:           sancho.Bool(false),
		Identify:        Identify,
		HashIdentities:  sancho.Bool(true),
		IdentitySalt:    cfg.IdentitySalt,
		HTTPClient:      hc,
		DisableCatalog:  true,
		// Usage only: settings in a team's Sancho never add tools, questions or text to what
		// its agents see. The empty AgentFeedback overrides SANCHO_AGENT_FEEDBACK, which
		// DisableSurveys leaves on.
		DisableRemoteConfig: true,
		DisableSurveys:      true,
		AgentFeedback:       &sancho.AgentFeedback{},
	})
}

func shutdown(c *sancho.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Shutdown(ctx)
}

// ShutdownTeamMonitoring flushes and stops every team's Sancho client.
func (s *Server) ShutdownTeamMonitoring(ctx context.Context) {
	s.monitors.mu.Lock()
	var clients []*sancho.Client
	for _, tm := range s.monitors.teams {
		if tm.client != nil {
			clients = append(clients, tm.client)
		}
	}
	s.monitors.teams = nil
	s.monitors.mu.Unlock()
	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Add(1)
		go func() { defer wg.Done(); _ = c.Shutdown(ctx) }()
	}
	wg.Wait()
}

func (s *Server) fetchTeamConfig(ctx context.Context, origin, team string) (monitoring.Config, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.o.APIURL+monitoring.ConfigPath+"?team="+url.QueryEscape(team), nil)
	if err != nil {
		return monitoring.Config{}, err
	}
	req.Host = hostOf(origin)
	req.Header.Set("X-Forwarded-Proto", schemeOf(origin))
	req.SetBasicAuth(url.QueryEscape(s.o.ClientID), url.QueryEscape(s.o.ClientSecret))
	resp, err := s.o.HTTP.Do(req)
	if err != nil {
		return monitoring.Config{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return monitoring.Config{}, nil
	case http.StatusOK:
		var cfg monitoring.Config
		if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
			return monitoring.Config{}, err
		}
		return cfg, nil
	}
	return monitoring.Config{}, fmt.Errorf("HTTP %d", resp.StatusCode)
}
