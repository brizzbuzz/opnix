package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestServiceDeclarations(t *testing.T) {
	for _, tc := range []struct {
		raw         string
		restart     bool
		wantRestart bool
		signal      string
	}{
		{`["app","app"]`, true, true, ""},
		{`["app"]`, false, false, ""},
		{`{"app":{}}`, true, true, ""},
		{`{"app":null}`, false, false, ""},
		{`{"app":{"restart":null,"signal":null,"after":null}}`, true, true, ""},
		{`{"app":{"restart":true,"signal":null,"after":["opnix-secrets.service"]}}`, false, true, ""},
		{`{"app":{"restart":true,"signal":"SIGHUP"}}`, true, false, "SIGHUP"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			var cfg Config
			if err := json.Unmarshal([]byte(`{"secrets":[{"services":`+tc.raw+`}],"templates":[{"content":"","services":`+tc.raw+`}]}`), &cfg); err != nil {
				t.Fatal(err)
			}
			want := []ServicePolicy{{Name: "app", Restart: tc.wantRestart, Signal: tc.signal, After: []string{"opnix-secrets.service"}}}
			seen := make(ServiceDeclarations)
			for _, raw := range []any{cfg.Secrets[0].Services, cfg.Templates[0].Services} {
				got, err := seen.Parse(raw, tc.restart)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("got %#v, %v; want %#v", got, err, want)
				}
			}
		})
	}
}

func TestInvalidServiceDeclarations(t *testing.T) {
	for _, raw := range []string{
		`"app"`, `[""]`, `["--help"]`, `["app*"]`, `{"app":{"signal":"not a signal"}}`, `["a b"]`, `{"":{}}`, `{"app":false}`,
		`{"app":{"signal":2}}`, `{"app":{"signal":""}}`, `{"app":{"after":"network.target"}}`,
		`{"app":{"resart":false}}`, `{"app":{},"app.service":{"signal":"SIGHUP"}}`,
	} {
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		if _, err := make(ServiceDeclarations).Parse(value, true); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
