package executor

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type orderKey struct{}

// net/http sorts headers; CC uses a bounded HTTP/1.1 writer to retain the
// registry's casing/order. Dialing still uses the same SSRF-checked transport.
func orderedRoundTrip(ctx context.Context, r *http.Request, tr *http.Transport, order []string) (*http.Response, error) {
	port := r.URL.Port()
	if port == "" {
		port = "443"
		if r.URL.Scheme == "http" {
			port = "80"
		}
	}
	address := net.JoinHostPort(r.URL.Hostname(), port)
	conn, err := tr.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	rawConn := conn
	stop := context.AfterFunc(ctx, func() { rawConn.Close() })
	success := false
	defer func() {
		if !success {
			stop()
			conn.Close()
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if r.URL.Scheme == "https" {
		cfg := tr.TLSClientConfig.Clone()
		cfg.ServerName = r.URL.Hostname()
		cfg.NextProtos = []string{"http/1.1"}
		secure := tls.Client(conn, cfg)
		if err = secure.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = secure
	}
	cleanup := func() { stop(); conn.Close() }
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if r.ContentLength < 0 {
		return nil, errors.New("ordered request requires known length")
	}
	writer := bufio.NewWriter(conn)
	if _, err = fmt.Fprintf(writer, "%s %s HTTP/1.1\r\nHost: %s\r\n", r.Method, r.URL.RequestURI(), r.URL.Host); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	writeHeader := func(k string) error {
		canonical := http.CanonicalHeaderKey(k)
		if seen[canonical] {
			return nil
		}
		seen[canonical] = true
		for _, v := range r.Header.Values(k) {
			if strings.ContainsAny(k+v, "\r\n") || strings.ContainsAny(k, ": \t") {
				return errors.New("invalid wire header")
			}
			if _, e := fmt.Fprintf(writer, "%s: %s\r\n", k, v); e != nil {
				return e
			}
		}
		return nil
	}
	for _, k := range order {
		if err = writeHeader(k); err != nil {
			return nil, err
		}
	}
	extras := []string{}
	for k := range r.Header {
		if !seen[k] && k != "Host" && k != "Content-Length" && k != "Connection" {
			extras = append(extras, k)
		}
	}
	sort.Strings(extras)
	for _, k := range extras {
		if err = writeHeader(k); err != nil {
			return nil, err
		}
	}
	if _, err = fmt.Fprintf(writer, "Content-Length: %d\r\nConnection: close\r\n\r\n", r.ContentLength); err != nil {
		return nil, err
	}
	if r.Body != nil {
		_, err = io.Copy(writer, r.Body)
		r.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	if err = writer.Flush(); err != nil {
		return nil, err
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), r)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	response.Body = &orderedBody{ReadCloser: response.Body, cleanup: cleanup}
	success = true
	return response, nil
}

type orderedBody struct {
	io.ReadCloser
	cleanup func()
	once    sync.Once
}

func (b *orderedBody) Close() error { b.once.Do(b.cleanup); return b.ReadCloser.Close() }
