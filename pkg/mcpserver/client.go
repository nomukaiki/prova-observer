package mcpserver

import (
	"net/http"

	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
)

// apiClient calls the Prova API as one agent.
type apiClient struct {
	proofs   provav1connect.ProofServiceClient
	evidence provav1connect.EvidenceServiceClient
	repos    provav1connect.RepositoryServiceClient
	apps     provav1connect.ApplicationServiceClient
	comments provav1connect.CommentServiceClient
	lanes    provav1connect.ReviewLaneServiceClient
	access   provav1connect.AccessServiceClient
	events   provav1connect.EventServiceClient
}

type bearerTransport struct {
	base   http.RoundTripper
	token  string
	host   string
	scheme string
}

func (t *bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	r.Header.Set("X-Forwarded-Proto", t.scheme)
	if t.host != "" {
		r.Host = t.host
	}
	return t.base.RoundTrip(r)
}

func (s *Server) client(origin, token string) *apiClient {
	base := s.o.HTTP.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	hc := &http.Client{Timeout: s.o.HTTP.Timeout, Transport: &bearerTransport{base: base, token: token, host: hostOf(origin), scheme: schemeOf(origin)}}
	u := s.o.APIURL + "/api"
	return &apiClient{
		proofs:   provav1connect.NewProofServiceClient(hc, u),
		evidence: provav1connect.NewEvidenceServiceClient(hc, u),
		repos:    provav1connect.NewRepositoryServiceClient(hc, u),
		apps:     provav1connect.NewApplicationServiceClient(hc, u),
		comments: provav1connect.NewCommentServiceClient(hc, u),
		lanes:    provav1connect.NewReviewLaneServiceClient(hc, u),
		access:   provav1connect.NewAccessServiceClient(hc, u),
		events:   provav1connect.NewEventServiceClient(hc, u),
	}
}
