package commserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quest-ICT/ken/internal/comm"
	"github.com/Quest-ICT/ken/internal/store"
)

// connectorSession is a claude.ai connector as Ken sees one: an OAuth grant, a station, and a
// conversation key. It is the caller that could never move a file before 6.2.0.
type connectorSession struct {
	sess    *mcp.ClientSession
	station string
	key     string
}

func (c connectorSession) call(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()
	args["session_key"] = c.key
	res, err := c.sess.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError {
		t.Fatalf("%s refused: %s", tool, toolResultText(res))
	}
	b, _ := json.Marshal(res.StructuredContent)
	out := map[string]any{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TWO CONNECTOR SESSIONS EXCHANGE A FILE USING NOTHING BUT WHAT THE TOOLS HAND THEM: the whole
// of Vlad's requirement, "Nothing should be needed to send the file to other session already
// registered into Ken". Every request to the relay is a plain http call with no credential,
// aimed at the URL exactly as the result gives it.
func TestConnectorSessionsExchangeAFileWithTheLinkAlone(t *testing.T) {
	ctx := context.Background()
	kb := newKB(t)
	cs, err := comm.Open(filepath.Join(t.TempDir(), "comm.db"), comm.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	if err := cs.Migrate(); err != nil {
		t.Fatal(err)
	}
	deps := Deps{Comm: cs, Store: kb}
	h := NewHTTPHandler(deps)
	mux := http.NewServeMux()
	mux.Handle("/mcp", testHandler(t, deps))
	mux.Handle("/comm/files/", NewFileHandler(deps, h))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	access := mintOAuth(t, kb, "read write "+store.ScopeKB+" "+store.ScopeCommSet+" "+store.ScopeStation)
	p, err := authenticate(ctx, kb, access, ScopeComm)
	if err != nil {
		t.Fatal(err)
	}
	connect := func(name string) connectorSession {
		t.Helper()
		stn, err := kb.CreateStation(ctx, name, "", p.ActorID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := kb.ClaimStationForSession(ctx, "conv-"+name, name, p.ActorID, stn.StationID); err != nil {
			t.Fatal(err)
		}
		sess, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx,
			&mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true,
				HTTPClient: &http.Client{Transport: bearerRT{token: access, base: http.DefaultTransport}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return connectorSession{sess: sess, station: stn.StationID, key: "conv-" + name}
	}
	from, to := connect("m600w"), connect("qatt")

	content := strings.Repeat("a file far too big to paste\n", 10_000)
	offer := from.call(t, "comm_file_offer", map[string]any{
		"to_station": to.station, "name": "$(touch pwned).txt", "size_bytes": len(content),
		"sha256": hexSHA([]byte(content)), "transfer": "upload",
	})
	upURL, _ := offer["upload_url"].(string)
	if !strings.HasPrefix(upURL, srv.URL+"/comm/files/") {
		t.Fatalf("upload_url = %q, want a whole URL on %s", upURL, srv.URL)
	}
	if path, _ := offer["upload_url_path"].(string); srv.URL+path != upURL {
		t.Fatalf("upload_url_path %q does not match upload_url %q", path, upURL)
	}
	if how, _ := offer["how_to"].(string); !strings.Contains(how, upURL) {
		t.Fatalf("how_to does not carry the link: %q", how)
	}
	// The link's life and the offer's are different clocks, and the result must not let one be
	// read as the other.
	soon := func(out map[string]any) {
		t.Helper()
		link, err := time.Parse(time.RFC3339, out["link_expires_at"].(string))
		if err != nil {
			t.Fatal(err)
		}
		whole, err := time.Parse(time.RFC3339, out["expires_at"].(string))
		if err != nil {
			t.Fatal(err)
		}
		ttl := time.Duration(comm.DefaultLimits().GrantTTLSeconds) * time.Second
		if left := time.Until(link); left > ttl || left < ttl-time.Minute {
			t.Fatalf("link_expires_at is %s away, want the link lifetime %s", left, ttl)
		}
		if !whole.After(link) {
			t.Fatalf("expires_at %s is not later than link_expires_at %s", whole, link)
		}
	}
	soon(offer)
	plain := func(method, url string, body io.Reader) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := plain("PUT", upURL, strings.NewReader(content)); code != http.StatusCreated {
		t.Fatalf("PUT with the link alone: HTTP %d %s", code, body)
	}

	poll := to.call(t, "comm_poll", map[string]any{"wait_seconds": -1})
	msgs, _ := poll["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("the receiver polled %d messages, want the offer", len(msgs))
	}
	file, _ := msgs[0].(map[string]any)["file"].(map[string]any)
	grant := to.call(t, "comm_file_grant", map[string]any{"attachment_id": file["attachment_id"]})
	soon(grant)
	downURL, _ := grant["download_url"].(string)
	if !strings.HasPrefix(downURL, srv.URL+"/comm/files/") {
		t.Fatalf("download_url = %q, want a whole URL on %s", downURL, srv.URL)
	}
	// The peer chose the name; the server must not hand it over inside a shell command.
	if how, _ := grant["how_to"].(string); !strings.Contains(how, downURL) || strings.Contains(how, "pwned") {
		t.Fatalf("how_to must carry the link and never the offered name: %q", how)
	}
	if code, body := plain("GET", downURL, nil); code != http.StatusOK || body != content {
		t.Fatalf("GET with the link alone: HTTP %d, %d bytes, want 200 and %d", code, len(body), len(content))
	}

	// Withdrawing the connector kills a link it already minted.
	late := to.call(t, "comm_file_grant", map[string]any{"attachment_id": file["attachment_id"]})
	grants, err := kb.ListOAuthGrants(ctx)
	if err != nil || len(grants) == 0 {
		t.Fatalf("grants: %v %d", err, len(grants))
	}
	for _, g := range grants {
		if err := kb.RevokeOAuthGrant(ctx, g.ID); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := plain("GET", late["download_url"].(string), nil); code != http.StatusNotFound {
		t.Fatalf("a link minted by a withdrawn connector: HTTP %d, want 404", code)
	}
}
