package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// THE FILE LINK, THROUGH THE BINARY THAT SHIPS. Two facts only main() decides: the relay is
// mounted where the link points, and the link names the origin callers reach Ken on, which
// behind a proxy is not the address the request arrived at.
func TestBinaryHandsOutAFileLinkThatWorksWithNoCredential(t *testing.T) {
	url := ken(t, "KEN_DEV_TOKEN=smoke-secret", "KEN_TRUSTED_PROXIES=127.0.0.1/32")

	sid := ""
	call := func(body string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, url+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer smoke-secret")
		req.Header.Set("X-Forwarded-Host", "ken.example.org")
		req.Header.Set("X-Forwarded-Proto", "https")
		if sid != "" {
			req.Header.Set("Mcp-Session-Id", sid)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("HTTP %d: %s", resp.StatusCode, out)
		}
		if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
			sid = s
		}
		return strings.ReplaceAll(string(out), `\"`, `"`)
	}
	tool := func(name, args string) string {
		t.Helper()
		return call(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args))
	}
	find := func(out, pattern string) string {
		t.Helper()
		m := regexp.MustCompile(pattern).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no %s in:\n%s", pattern, out)
		}
		return m[1]
	}
	call(initBody)
	tool("station_me", `{"session_key":"file-a","station_label":"file-a"}`)
	b := find(tool("station_me", `{"session_key":"file-b","station_label":"file-b"}`), `"station_id":\s*"([0-9A-Za-z]{16})"`)

	const content = "moved with nothing but a link"
	sum := sha256.Sum256([]byte(content))
	offer := tool("comm_file_offer", fmt.Sprintf(
		`{"session_key":"file-a","to_station":%q,"name":"f.txt","size_bytes":%d,"sha256":%q,"transfer":"upload"}`,
		b, len(content), hex.EncodeToString(sum[:])))
	up := find(offer, `"upload_url":\s*"https://ken\.example\.org(/comm/files/[0-9A-Za-z]{40})"`)

	send := func(method, path string, body io.Reader) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, url+path, body)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	if c, out := send(http.MethodPut, up, strings.NewReader(content)); c != http.StatusCreated {
		t.Fatalf("PUT with the link alone: %d %s", c, out)
	}
	att := find(tool("comm_poll", `{"session_key":"file-b","wait_seconds":-1}`), `"attachment_id":\s*"([0-9A-Za-z]+)"`)
	down := find(tool("comm_file_grant", fmt.Sprintf(`{"session_key":"file-b","attachment_id":%q}`, att)),
		`"download_url":\s*"https://ken\.example\.org(/comm/files/[0-9A-Za-z]{40})"`)
	if c, out := send(http.MethodGet, down, nil); c != http.StatusOK || out != content {
		t.Fatalf("GET with the link alone: %d %q", c, out)
	}
	if c, _ := send(http.MethodGet, down, nil); c != http.StatusNotFound {
		t.Fatalf("the same link a second time: %d, want 404", c)
	}
}
