package httpx

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

func ID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("secure random unavailable")
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return hex.EncodeToString(b[:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" + hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:])
}
func UUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for _, i := range []int{8, 13, 18, 23} {
		if s[i] != '-' {
			return false
		}
	}
	_, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	return err == nil
}
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func Error(w http.ResponseWriter, status int, code string) {
	if status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	JSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": http.StatusText(status), "requestId": w.Header().Get("X-Request-Id")}})
}
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	if ct := strings.Split(r.Header.Get("Content-Type"), ";")[0]; ct != "application/json" {
		return errors.New("JSON required")
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !utf8.Valid(raw) || len(strings.TrimSpace(string(raw))) == 0 || strings.TrimSpace(string(raw))[0] != '{' {
		return errors.New("invalid body")
	}
	if err = exactFields(raw, reflect.TypeOf(v)); err != nil {
		return err
	}
	// Reject duplicate object keys before typed decoding to avoid ambiguous policy.
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if err = unique(d); err != nil {
		return err
	}
	if _, err = d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	d = json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
func ValidateJSON(raw []byte) error {
	if !utf8.Valid(raw) || len(strings.TrimSpace(string(raw))) == 0 || strings.TrimSpace(string(raw))[0] != '{' {
		return errors.New("invalid object")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if err := unique(d); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func exactFields(raw []byte, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.PkgPath() == "time" {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	allowed := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "" {
			name = f.Name
		}
		allowed[name] = f.Type
	}
	for name, value := range fields {
		ft, ok := allowed[name]
		if !ok {
			return errors.New("unknown field")
		}
		if string(value) == "null" && ft.Kind() != reflect.Pointer {
			return errors.New("null field")
		}
		if err := exactFields(value, ft); err != nil {
			return err
		}
	}
	return nil
}
func unique(d *json.Decoder) error {
	t, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	if delim == '{' {
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return e
			}
			s := k.(string)
			if seen[s] {
				return errors.New("duplicate key")
			}
			seen[s] = true
			if e = unique(d); e != nil {
				return e
			}
		}
	} else if delim == '[' {
		for d.More() {
			if err = unique(d); err != nil {
				return err
			}
		}
	} else {
		return errors.New("invalid JSON")
	}
	_, err = d.Token()
	return err
}
func Text(s string, min, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) >= min && utf8.RuneCountInString(s) <= max
}
func Page(r *http.Request) (int, string, error) {
	n := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		v, e := strconv.Atoi(raw)
		if e != nil || v < 1 || v > 100 {
			return 0, "", errors.New("invalid limit")
		}
		n = v
	}
	cursor := r.URL.Query().Get("cursor")
	after := ""
	if cursor != "" {
		b, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil || len(cursor) > 2048 || !UUID(string(b)) {
			return 0, "", errors.New("invalid cursor")
		}
		after = string(b)
	}
	return n, after, nil
}
func Cursor(id string) *string { s := base64.RawURLEncoding.EncodeToString([]byte(id)); return &s }
