// Command mcp serves Prova's MCP endpoint (streamable HTTP, stateless). It is reached
// through the api's /mcp proxy so that both share one public origin.
//
// Environment:
//
//	PROVA_MCP_ADDR            listen address (default :8081)
//	PROVA_PUBLIC_URL          public origin (default http://localhost:8080)
//	PROVA_API_URL             where the api is reachable from here (default http://localhost:8080)
//	PROVA_MCP_CLIENT_SECRET   shared with the api for token exchange (required)
//	SANCHO_TOKEN, SANCHO_ENDPOINT  optional usage monitoring of every team with the operator's
//	                          Sancho server; payloads are never captured and agent/team ids
//	                          are hashed. Teams can also connect their own Sancho server in
//	                          Settings > Sancho (ADR 0042).
//	PROVA_SANCHO_ALLOW_PRIVATE_ENDPOINTS  local development only: let teams' Sancho
//	                          endpoints be private addresses (default false)
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sancho "github.com/nomukaiki/sancho-observer/sdk/go"

	"github.com/nomukaiki/prova-observer/pkg/buildinfo"
	"github.com/nomukaiki/prova-observer/pkg/config"
	"github.com/nomukaiki/prova-observer/pkg/httpserver"
	"github.com/nomukaiki/prova-observer/pkg/mcpserver"
)

func main() {
	log := config.Logger("mcp")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	monitor := sancho.NewClient(&sancho.Options{
		ServerName:      "prova",
		ServerVersion:   buildinfo.Version,
		CapturePayloads: sancho.Bool(false), // evidence may be sensitive: never send arguments or results
		Identify:        mcpserver.Identify,
		HashIdentities:  sancho.Bool(true),
	})
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = monitor.Shutdown(sctx)
	}()
	if monitor.Enabled() {
		log.Info("usage monitoring with Sancho enabled")
	}

	var teamHTTP *http.Client
	if config.Bool("PROVA_SANCHO_ALLOW_PRIVATE_ENDPOINTS", false) {
		teamHTTP = &http.Client{Timeout: 10 * time.Second}
	}
	srv, err := mcpserver.New(mcpserver.Options{
		APIURL:             config.String("PROVA_API_URL", "http://localhost:8080"),
		PublicURL:          config.String("PROVA_PUBLIC_URL", "http://localhost:8080"),
		ClientSecret:       os.Getenv("PROVA_MCP_CLIENT_SECRET"),
		Sancho:             monitor,
		TeamMonitoringHTTP: teamHTTP,
		Version:            buildinfo.Version,
		Logger:             log,
		// Video frames for view_evidence (ADR 0043): a path, or "off"; empty looks on PATH.
		FFmpeg: os.Getenv("PROVA_FFMPEG"),
	})
	if err != nil {
		log.Error("mcp", "err", err)
		os.Exit(1)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.ShutdownTeamMonitoring(sctx)
	}()
	go func() { <-ctx.Done(); srv.EndEventStreams() }() // else they hold up the shutdown
	mux := http.NewServeMux()
	mux.Handle("/mcp", srv.Handler())
	if err := httpserver.Run(ctx, config.String("PROVA_MCP_ADDR", ":8081"), mux, nil); err != nil {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}
