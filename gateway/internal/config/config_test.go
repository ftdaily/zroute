package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAllowLocalIsExplicit(t *testing.T){for _,v:=range []string{"","false","true","invalid"}{c,err:=Load(func(k string)string{if k=="ZROUTE_ALLOW_LOCAL_UPSTREAM"{return v};return ""});if v=="invalid"{if err==nil{t.Fatal("invalid boolean accepted")};continue};if err!=nil||c.AllowLocalUpstream!=(v=="true"){t.Fatal(v,c,err)}}}
func TestLoadAndRedact(t *testing.T) {
	env := map[string]string{"ZROUTE_ADMIN_TOKEN": "secret-admin", "ZROUTE_ENCRYPTION_KEY": strings.Repeat("ab", 32), "ZROUTE_POSTGRES_DSN": "postgres://secret-db", "ZROUTE_LISTEN_ADDR": "127.0.0.1:0"}
	c, err := Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != "127.0.0.1:0" {
		t.Fatal(c.ListenAddr)
	}
	b, _ := json.Marshal(c.Summary())
	for _, s := range []string{"secret-admin", "secret-db", strings.Repeat("ab", 32)} {
		if strings.Contains(string(b), s) {
			t.Fatal("secret leaked")
		}
	}
	env["ZROUTE_ENCRYPTION_KEY"] = "bad"
	if _, err = Load(func(k string) string { return env[k] }); err == nil {
		t.Fatal("invalid encryption key accepted")
	}
}
