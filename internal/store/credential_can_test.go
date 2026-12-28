package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// CredentialCan is what stops a file link outliving the credential that minted it. Every "no"
// here has a "yes" beside it, or the refusals would prove only that nothing ever passes.
func TestCredentialCan(t *testing.T) {
	st := viaCommStore(t)
	ctx := context.Background()
	can := func(handle, capability string) bool {
		t.Helper()
		ok, err := st.CredentialCan(ctx, handle, capability)
		if err != nil {
			t.Fatalf("CredentialCan(%q, %q): %v", handle, capability, err)
		}
		return ok
	}
	ai, err := st.FindOrCreateActor(ctx, "ai", "agent")
	if err != nil {
		t.Fatal(err)
	}
	human, err := st.FindOrCreateActor(ctx, "human", "curator")
	if err != nil {
		t.Fatal(err)
	}

	// API tokens.
	issue := func(scopes ...string) string {
		t.Helper()
		if _, err := st.IssueToken(ctx, ai, scopes, "t"); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := st.R.QueryRowContext(ctx, `SELECT token_id FROM api_token ORDER BY id DESC LIMIT 1`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	full, narrow := issue("comm", "comm-file"), issue("comm")
	if !can(full, "comm-file") {
		t.Error("a live token holding comm-file was refused")
	}
	if can(narrow, "comm-file") {
		t.Error("a token without comm-file was accepted")
	}
	if err := st.RevokeToken(ctx, full); err != nil {
		t.Fatal(err)
	}
	if can(full, "comm-file") {
		t.Error("a revoked token was accepted")
	}

	// Connector grants, the case the whole estate runs on.
	client, err := st.RegisterOAuthClient(ctx, "c", []string{"https://example.invalid/cb"})
	if err != nil {
		t.Fatal(err)
	}
	grant := func(scope string) (int64, string) {
		t.Helper()
		code, err := st.CreateOAuthGrantAndCode(ctx, NewAuthCode{ClientID: client, ConnectorActorID: ai,
			HumanActorID: human, RedirectURI: "https://example.invalid/cb", Scope: scope}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		cd, err := st.PeekOAuthCode(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		return cd.GrantID, "oauth-" + strconv.FormatInt(cd.GrantID, 10)
	}
	id, handle := grant("read write " + ScopeCommSet)
	if !can(handle, "comm-file") {
		t.Error("a live connector grant carrying messaging was refused")
	}
	if _, kbOnly := grant("read write " + ScopeKB); can(kbOnly, "comm-file") {
		t.Error("a connector grant without messaging was accepted")
	}
	if err := st.RevokeOAuthGrant(ctx, id); err != nil {
		t.Fatal(err)
	}
	if can(handle, "comm-file") {
		t.Error("a withdrawn connector grant was accepted")
	}

	// Handles that name nothing fail closed.
	for _, h := range []string{"", "nosuch", "oauth-", "oauth-x", "oauth-999999", "dev"} {
		if can(h, "comm-file") {
			t.Errorf("handle %q names no credential and was accepted", h)
		}
	}
}
