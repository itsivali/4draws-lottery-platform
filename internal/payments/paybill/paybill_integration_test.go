//go:build integration

package paybill_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/daraja"
	"github.com/itsivali/4draws-lottery-platform/internal/payments/paybill"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/config"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
)

// secret stands for the callback path segment; built at run time so no scanner mistakes it for a credential.
var secret = strings.Repeat("c", 32)

type fake struct {
	v, c, rt string
	calls    int
	err      error
}

func (f *fake) RegisterC2BURLs(_ context.Context, v, c, rt string) error {
	f.calls++
	f.v, f.c, f.rt = v, c, rt
	return f.err
}

func cfg(base string) config.Payments {
	return config.Payments{BaseURL: base, C2BShortCode: "600992", CallbackPath: secret, PublicURL: "https://api.4draws.co.ke"}
}

func TestRegister_SendsTheNewHostHidesTheSecretAndAuditsEveryAttempt(t *testing.T) {
	for _, role := range []string{"app_api", "app_worker"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			pool := testpg.Pool(t, role)
			f := &fake{}
			svc := paybill.New(pool, f, audit.NewWriter(), cfg(config.SandboxURL))

			st, err := svc.Status(ctx)
			if err != nil || st.Last != nil || st.Environment != "sandbox" || st.ShortCode != "600992" ||
				st.ValidationURL != "https://api.4draws.co.ke/hooks/c2b/…/validate" || strings.Contains(st.ConfirmationURL, secret) {
				t.Fatalf("status %+v %v", st, err)
			}
			if _, err := svc.Register(ctx, "", ""); !errors.Is(err, paybill.ErrNoOperator) {
				t.Fatalf("anonymous: %v", err)
			}

			r, err := svc.Register(ctx, "staff:1", "")
			if err != nil || !r.OK || r.At.IsZero() {
				t.Fatalf("register %+v %v", r, err)
			}
			if f.v != "https://api.4draws.co.ke/hooks/c2b/"+secret+"/validate" || f.c != "https://api.4draws.co.ke/hooks/c2b/"+secret+"/confirm" ||
				f.rt != daraja.C2BCancelOnTimeout {
				t.Fatalf("sent %q %q %q", f.v, f.c, f.rt)
			}

			f.err = errors.New("daraja rejected: registerurl status 400 code 400.003.02 \"Invalid URL https://api.4draws.co.ke/hooks/c2b/" + secret + "/validate\"")
			r, err = svc.Register(ctx, "staff:2", "")
			if err != nil || r.OK || !strings.Contains(r.Error, "400.003.02") || strings.Contains(r.Error, secret) {
				t.Fatalf("refused %+v %v", r, err)
			}
			st, err = svc.Status(ctx)
			if err != nil || st.Last == nil || st.Last.OK || st.Last.Operator != "staff:2" || !strings.Contains(st.Last.Error, "400.003.02") {
				t.Fatalf("last %+v %v", st.Last, err)
			}
			var leaked int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit.audit_log WHERE entity_type = 'paybill' AND details::text LIKE '%' || $1 || '%'`, secret).Scan(&leaked); err != nil || leaked != 0 {
				t.Fatalf("secret in the audit log: %d %v", leaked, err)
			}
		})
	}
}

func TestRegister_ProductionNeedsTheShortcodeTypedBack(t *testing.T) {
	ctx := context.Background()
	f := &fake{}
	svc := paybill.New(testpg.Pool(t, "app_api"), f, audit.NewWriter(), cfg("https://api.safaricom.co.ke"))
	for _, typed := range []string{"", "600991"} {
		if _, err := svc.Register(ctx, "staff:1", typed); !errors.Is(err, paybill.ErrConfirmationRequired) {
			t.Fatalf("%q: %v", typed, err)
		}
	}
	if f.calls != 0 {
		t.Fatal("Daraja was called without the confirmation")
	}
	if r, err := svc.Register(ctx, "staff:1", " 600992 "); err != nil || !r.OK || f.calls != 1 {
		t.Fatalf("confirmed %+v %v", r, err)
	}
}

func TestNew_NilWithoutAPaybill(t *testing.T) {
	if paybill.New(nil, &fake{}, audit.NewWriter(), config.Payments{}) != nil {
		t.Fatal("a service without a shortcode")
	}
}
