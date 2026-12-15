package config

import "testing"

func TestLoadTurnstile(t *testing.T) {
	for name, c := range map[string]struct {
		secret, mode, hosts string
		want                string
		hostN               int
		bad                 bool
	}{
		"nothing set is off":                  {want: "off"},
		"a secret alone records":              {secret: "s", want: "record"},
		"require with a secret":               {secret: "s", mode: "require", hosts: "4draws.co.ke, Backoffice.4draws.co.ke", want: "require", hostN: 2},
		"require without a secret is refused": {mode: "require", bad: true},
		"record without a secret is refused":  {mode: "record", bad: true},
		"an unknown mode is refused":          {secret: "s", mode: "strict", bad: true},
		"off with a secret stays off":         {secret: "s", mode: "off", want: "off"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TURNSTILE_SECRET_KEY", c.secret)
			t.Setenv("TURNSTILE_MODE", c.mode)
			t.Setenv("TURNSTILE_HOSTNAMES", c.hosts)
			got, err := loadTurnstile()
			if c.bad {
				if err == nil {
					t.Fatalf("accepted %+v", got)
				}
				return
			}
			if err != nil || got.Mode != c.want || len(got.Hostnames) != c.hostN {
				t.Fatalf("got %+v %v", got, err)
			}
			if c.hostN > 0 && got.Hostnames[1] != "backoffice.4draws.co.ke" {
				t.Fatalf("hostnames not normalised: %v", got.Hostnames)
			}
		})
	}
}
