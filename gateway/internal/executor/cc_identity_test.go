package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"zroute/gateway/internal/registry"
)

func syntheticCC(t *testing.T) (*registry.Registry, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile("../../../contracts/registry/providers/claude-code-compatible.json")
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	i := p["identity"].(map[string]any)
	i["clientVersion"] = "9.8.7"
	i["buildRevision"] = "synthetic"
	i["entrypoint"] = "test-entry"
	i["userAgentTemplate"] = "fixture/{version}/{buildRevision}/{entrypoint}"
	i["billingHeaderTemplate"] = "fixture-billing: version={version}.{buildRevision}; entry={entrypoint}; cch={cch};"
	i["sentinelSystemPrompt"] = "SYNTHETIC SENTINEL"
	s := i["stainless"].(map[string]any)
	for key := range s {
		s[key] = "synthetic-" + key
	}
	c := i["cch"].(map[string]any)
	c["seedHex"] = "0x123"
	c["maskHex"] = "0xff"
	c["tokenWidth"] = float64(2)
	c["placeholder"] = "cch=00;"
	c["systemAnchor"] = `"text":"fixture-billing`
	i["bodyFieldOrder"] = []string{"system", "metadata", "stream", "messages", "model", "max_tokens"}
	i["headerOrder"] = []string{"x-app", "Authorization", "User-Agent", "Accept", "Content-Type", "X-Claude-Code-Session-Id"}
	p["anthropicBeta"].(map[string]any)["static"] = []string{"synthetic-beta"}
	p["staticHeaders"].(map[string]any)["x-app"] = "synthetic-app"
	dir := t.TempDir()
	b, _ := json.Marshal(p)
	if err = os.WriteFile(filepath.Join(dir, "cc.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r, p
}
func TestCCSyntheticIdentityAndSigning(t *testing.T) {
	r, fixture := syntheticCC(t)
	p, _ := r.Get("cc")
	payload := []byte(`{"model":"literal","max_tokens":128,"messages":[{"role":"user","content":"cch=00; must remain"}],"system":[{"type":"text","text":"protected instruction"}],"stream":false}`)
	original := append([]byte(nil), payload...)
	signed, err := ccBody(payload, p, "session", "account")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload, original) {
		t.Fatal("snapshot modified")
	}
	i := fixture["identity"].(map[string]any)
	if !bytes.Contains(signed, []byte("fixture-billing: version=9.8.7.synthetic; entry=test-entry;")) || !bytes.Contains(signed, []byte(i["sentinelSystemPrompt"].(string))) || !bytes.Contains(signed, []byte("cch=00; must remain")) {
		t.Fatal(string(signed))
	}
	if !bytes.HasPrefix(signed, []byte(`{"system":`)) {
		t.Fatal("body ordering ignored")
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(signed, &fields)
	var blocks []map[string]string
	_ = json.Unmarshal(fields["system"], &blocks)
	tokenPattern := regexp.MustCompile(`cch=([0-9a-f]{2});`)
	match := tokenPattern.FindStringSubmatch(blocks[0]["text"])
	if len(match) != 2 {
		t.Fatal("billing unsigned")
	}
	unsigned := bytes.Replace(signed, []byte(match[0]), []byte(p.Identity.CCH.Placeholder), 1)
	view := regexp.MustCompile(p.Identity.CCH.EmptyModelRegex).ReplaceAll(unsigned, []byte(`"model":""`))
	view = regexp.MustCompile(p.Identity.CCH.StripMaxTokensRegex).ReplaceAll(view, nil)
	seed, _ := strconv.ParseUint(p.Identity.CCH.SeedHex, 0, 64)
	mask, _ := strconv.ParseUint(p.Identity.CCH.MaskHex, 0, 64)
	want := fmt.Sprintf("%02x", xxhash64(view, seed)&mask)
	if match[1] != want {
		t.Fatal("incorrect CCH", match[1], want)
	}
	req, _ := http.NewRequest("POST", "https://example.test", nil)
	if err = ccHeaders(req, p, "session"); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("User-Agent") != "fixture/9.8.7/synthetic/test-entry" || req.Header.Get("x-app") != "synthetic-app" || req.Header.Get("anthropic-beta") != "synthetic-beta" {
		t.Fatal(req.Header)
	}
	for header, key := range map[string]string{"X-Stainless-Lang": "lang", "X-Stainless-Runtime": "runtime", "X-Stainless-Package-Version": "packageVersion", "X-Stainless-Runtime-Version": "runtimeVersion", "X-Stainless-OS": "os", "X-Stainless-Arch": "arch", "X-Stainless-Retry-Count": "retryCount", "X-Stainless-Timeout": "timeoutSeconds"} {
		if req.Header.Get(header) != "synthetic-"+key {
			t.Fatal(header, req.Header)
		}
	}
}
func TestCCEnvOverrides(t *testing.T) {
	r, _ := syntheticCC(t)
	p, _ := r.Get("cc")
	t.Setenv(p.Identity.VersionEnvOverride, "8.7.6")
	t.Setenv(p.Identity.BuildRevisionEnvOverride, "env-build")
	req, _ := http.NewRequest("POST", "https://example.test", nil)
	if err := ccHeaders(req, p, "session"); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("User-Agent") != "fixture/8.7.6/env-build/test-entry" {
		t.Fatal(req.Header)
	}
	payload := []byte(`{"model":"m","max_tokens":1,"messages":[]}`)
	signed, err := ccBody(payload, p, "session", "account")
	if err != nil || !bytes.Contains(signed, []byte("version=8.7.6.env-build")) {
		t.Fatal(string(signed), err)
	}
	t.Setenv(p.Identity.VersionEnvOverride, "invalid\r\nheader")
	if ccHeaders(req, p, "session") == nil {
		t.Fatal("header injection accepted")
	}
}
func TestXXHashReferenceVectors(t *testing.T) {
	for _, tt := range []struct {
		input string
		seed  uint64
		want  uint64
	}{{"", 0, 0xef46db3751d8e999}, {"a", 0, 0xd24ec4f1a98c6e5b}, {"abc", 0, 0x44bc2cf5ad770999}, {strings.Repeat("x", 31), 0x123, 0x8452ef157af34266}, {strings.Repeat("x", 32), 0x123, 0x217d748906b349eb}, {strings.Repeat("x", 33), 0x123, 0x7c1e506108eecefa}, {strings.Repeat("0123456789abcdef", 8), 0x123, 0x3dc522bd239ab391}} {
		if got := xxhash64([]byte(tt.input), tt.seed); got != tt.want {
			t.Fatalf("XXH64 %q: %x != %x", tt.input, got, tt.want)
		}
	}
}
func TestCCHeaderWireOrder(t *testing.T) {
	r, _ := syntheticCC(t)
	p, _ := r.Get("cc")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan []string, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		reader := bufio.NewReader(c)
		lines := []string{}
		for {
			line, e := reader.ReadString('\n')
			if e != nil {
				return
			}
			if line == "\r\n" {
				break
			}
			lines = append(lines, strings.TrimSpace(line))
		}
		received <- lines
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
	}()
	req, _ := http.NewRequest("POST", "http://"+listener.Addr().String()+"/", strings.NewReader("{}"))
	ccHeaders(req, p, "session")
	req.Header.Set("Authorization", "Bearer fake")
	req = req.WithContext(context.WithValue(req.Context(), orderKey{}, p.Identity.HeaderOrder))
	res, err := NewClient(true).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	lines := <-received
	previous := -1
	for _, header := range p.Identity.HeaderOrder {
		if req.Header.Get(header) == "" {
			continue
		}
		index := -1
		for j, line := range lines {
			if strings.HasPrefix(line, header+":") {
				index = j
				break
			}
		}
		if index <= previous {
			t.Fatal("registry order/case ignored", header, lines)
		}
		previous = index
	}
}
