package api_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestTrustedIssuers: team admins add and remove the Claude organizations trusted for
// auto-connect; members only read them, and each team sees only its own (ADR 0040).
func TestTrustedIssuers(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	admin := e.join(t, e.orgA, store.RoleOwner)
	member := e.join(t, e.orgA, store.RoleMember)
	other := e.join(t, e.orgB, store.RoleOwner)
	ac, mc, oc := e.personAccess("a.test", admin), e.personAccess("a.test", member), e.personAccess("b.test", other)
	const iss = "https://identity.anthropic.com/issuers/iss_njfczuj6znhkjxzgwruadj"

	for _, bad := range []string{"", "http://identity.anthropic.com/issuers/iss_x", "https://identity.anthropic.com.evil.test/issuers/iss_x",
		"https://identity.anthropic.com/issuers/iss_x/extra", "https://accounts.google.com"} {
		if _, err := ac.AddTrustedIssuer(ctx, connect.NewRequest(&provav1.AddTrustedIssuerRequest{Issuer: bad})); code(err) != connect.CodeInvalidArgument {
			t.Errorf("add %q: %v", bad, err)
		}
	}
	// Pasted with spaces and a trailing slash, it is stored as Claude shows it.
	res, err := ac.AddTrustedIssuer(ctx, connect.NewRequest(&provav1.AddTrustedIssuerRequest{Issuer: "  " + iss + "/ "}))
	if err != nil || res.Msg.GetIssuer().GetIssuer() != iss {
		t.Fatalf("add: %+v %v", res, err)
	}
	if _, err := ac.AddTrustedIssuer(ctx, connect.NewRequest(&provav1.AddTrustedIssuerRequest{Issuer: iss})); err != nil {
		t.Fatalf("add again: %v", err)
	}
	list, err := mc.ListTrustedIssuers(ctx, connect.NewRequest(&provav1.ListTrustedIssuersRequest{}))
	if err != nil || len(list.Msg.GetIssuers()) != 1 || list.Msg.GetAuthorizationServer() != "http://a.test" {
		t.Fatalf("member list: %+v %v", list, err)
	}
	if _, err := mc.AddTrustedIssuer(ctx, connect.NewRequest(&provav1.AddTrustedIssuerRequest{Issuer: iss + "2"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member adds: %v", err)
	}
	if _, err := mc.RemoveTrustedIssuer(ctx, connect.NewRequest(&provav1.RemoveTrustedIssuerRequest{Issuer: iss})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member removes: %v", err)
	}
	// Another team neither sees nor removes it.
	if l, err := oc.ListTrustedIssuers(ctx, connect.NewRequest(&provav1.ListTrustedIssuersRequest{})); err != nil || len(l.Msg.GetIssuers()) != 0 {
		t.Fatalf("other team list: %+v %v", l, err)
	}
	if _, err := oc.RemoveTrustedIssuer(ctx, connect.NewRequest(&provav1.RemoveTrustedIssuerRequest{Issuer: iss})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team removes: %v", err)
	}
	if _, err := ac.RemoveTrustedIssuer(ctx, connect.NewRequest(&provav1.RemoveTrustedIssuerRequest{Issuer: iss})); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if l, _ := ac.ListTrustedIssuers(ctx, connect.NewRequest(&provav1.ListTrustedIssuersRequest{})); len(l.Msg.GetIssuers()) != 0 {
		t.Fatalf("after remove: %+v", l.Msg)
	}
}
