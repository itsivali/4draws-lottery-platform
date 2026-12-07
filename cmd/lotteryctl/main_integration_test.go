//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/4draws-lottery-platform/internal/audit"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/clock"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/config"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/crypto"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/db"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/testpg"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/totp"
	"github.com/itsivali/4draws-lottery-platform/internal/staff"
)

func TestRun_PaymentsReconcilePrintsACleanReportOnAFreshDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", testpg.Migrated(t))
	for _, k := range []string{"AUTH_KEY", "TOKEN_SEED", "DATA_KEY", "DATA_KEYS", "IDENTITY_KEY", "VALKEY_ADDR", "DARAJA_CONSUMER_KEY"} {
		t.Setenv(k, "")
	}
	var out bytes.Buffer
	if err := run(context.Background(), command{name: "payments reconcile"}, &out); err != nil {
		t.Fatalf("reconcile: %v\n%s", err, out.String())
	}
	var r struct {
		OK         bool                `json:"ok"`
		Mismatches map[string][]string `json:"mismatches"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.OK || len(r.Mismatches) != 0 {
		t.Fatalf("report = %s (%v)", out.String(), err)
	}
}

// ADR 0032: an operator action signs the staff member in with their back-office password; the action is audited under
// their staff id, never under a name they typed.
func TestRun_OperatorActionsSignTheStaffMemberIn(t *testing.T) {
	t.Setenv("DATABASE_URL", testpg.Migrated(t))
	t.Setenv("AUTH_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("TOKEN_SEED", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("DATA_KEYS", "1:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("IDENTITY_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("VALKEY_ADDR", "valkey:6379")
	t.Setenv("TRUSTED_PROXY_HEADER", "none")
	for _, k := range []string{"DATA_KEY", "DARAJA_CONSUMER_KEY", "STAFF_BOOTSTRAP_ADMIN", "STAFF_BOOTSTRAP_PASSWORD"} {
		t.Setenv(k, "")
	}
	ctx := context.Background()
	var out bytes.Buffer
	if err := run(ctx, command{name: "staff password", email: opID, password: "a long temporary phrase", admin: true}, &out); err != nil {
		t.Fatal(err)
	}
	typed := "a long temporary phrase"
	readPassword = func(string) (string, error) { return typed, nil }
	t.Cleanup(func() { readPassword = func(string) (string, error) { return "", nil } })
	reverse := command{name: "payments reverse", receipt: "NOPE", reason: "x", operator: opID}
	if err := run(ctx, reverse, &out); err == nil || !strings.Contains(err.Error(), "temporary") {
		t.Fatalf("with a temporary password: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	svc := staff.NewService(pool, clock.Postgres{}, nil, audit.NewWriter(), crypto.MAC(cfg.API.AuthKey, "staff-password-pepper"))
	sess, err := svc.SignInWithPassword(ctx, opID, typed)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ChangePassword(ctx, sess.Member, sess.Token, typed, "my own chosen passphrase"); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, reverse, &out); err == nil || !strings.Contains(err.Error(), "sign-in refused") {
		t.Fatalf("with a wrong password: %v", err)
	}
	typed = "my own chosen passphrase"
	// two-step sign-in (ADR 0047): not set up, the CLI sends the member to the back office first
	if err := run(ctx, reverse, &out); err == nil || !strings.Contains(err.Error(), "two-step") {
		t.Fatalf("without two-step sign-in: %v", err)
	}
	keys, err := crypto.NewKeyring(cfg.API.DataKeyActive, cfg.API.DataKeys)
	if err != nil {
		t.Fatal(err)
	}
	two := staff.NewService(pool, clock.Postgres{}, nil, audit.NewWriter(), crypto.MAC(cfg.API.AuthKey, "staff-password-pepper")).WithTwoStep(keys)
	s2, err := two.SignInWithPassword(ctx, opID, typed)
	if err != nil {
		t.Fatal(err)
	}
	e, err := two.StartTwoStep(ctx, s2.Member)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := totp.Decode(e.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := two.CompleteTwoStep(ctx, s2.Member, totp.Code(secret, totp.Step(time.Now()))); err != nil {
		t.Fatal(err)
	}
	code := "000000"
	readPassword = func(prompt string) (string, error) {
		if strings.HasPrefix(prompt, "Code") {
			return code, nil
		}
		return typed, nil
	}
	if err := run(ctx, reverse, &out); err == nil || !strings.Contains(err.Error(), "code is wrong") {
		t.Fatalf("a wrong code: %v", err)
	}
	code = totp.Code(secret, totp.Step(time.Now())+1) // the next step: the one used to enrol cannot be used again
	err = run(ctx, reverse, &out)
	if err == nil || strings.Contains(err.Error(), "sign-in") || strings.Contains(err.Error(), "two-step") {
		t.Fatalf("signed in, reversing an unknown receipt: %v", err)
	}
	var actor string
	if err := pool.QueryRow(ctx, `SELECT actor_id FROM audit.audit_log WHERE action = 'staff.sign_in' ORDER BY id DESC LIMIT 1`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if actor != sess.Member.Operator() {
		t.Fatalf("signed in as %q, want %q", actor, sess.Member.Operator())
	}
}

func TestRun_TicketsReconcilePrintsACleanReportOnAFreshDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", testpg.Migrated(t))
	for _, k := range []string{"AUTH_KEY", "TOKEN_SEED", "DATA_KEY", "DATA_KEYS", "IDENTITY_KEY", "VALKEY_ADDR", "DARAJA_CONSUMER_KEY"} {
		t.Setenv(k, "")
	}
	var out bytes.Buffer
	if err := run(context.Background(), command{name: "tickets reconcile"}, &out); err != nil {
		t.Fatalf("reconcile: %v\n%s", err, out.String())
	}
	var r struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.OK {
		t.Fatalf("report = %s (%v)", out.String(), err)
	}
}

func TestRun_StaffPasswordLetsALockedOutOwnerBackIn(t *testing.T) {
	t.Setenv("DATABASE_URL", testpg.Migrated(t))
	t.Setenv("AUTH_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("TOKEN_SEED", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("DATA_KEYS", "1:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("IDENTITY_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	t.Setenv("VALKEY_ADDR", "valkey:6379")
	t.Setenv("TRUSTED_PROXY_HEADER", "none")
	for _, k := range []string{"DATA_KEY", "DARAJA_CONSUMER_KEY", "STAFF_BOOTSTRAP_ADMIN", "STAFF_BOOTSTRAP_PASSWORD"} {
		t.Setenv(k, "")
	}
	var out bytes.Buffer
	// nobody exists yet: without -admin there is nobody to give a password to
	if err := run(context.Background(), command{name: "staff password", email: "owner@example.com", password: "a long temporary phrase"}, &out); err == nil {
		t.Fatal("an unknown member got a password")
	}
	if err := run(context.Background(), command{name: "staff password", email: "owner@example.com", password: "short", admin: true}, &out); err == nil {
		t.Fatal("a short password was accepted")
	}
	out.Reset()
	if err := run(context.Background(), command{name: "staff password", email: "Owner@Example.com", password: "a long temporary phrase", admin: true}, &out); err != nil {
		t.Fatalf("staff password: %v\n%s", err, out.String())
	}
	if !bytes.Contains(out.Bytes(), []byte("owner@example.com has a temporary password")) || !bytes.Contains(out.Bytes(), []byte("[admin]")) {
		t.Fatalf("output: %s", out.String())
	}
	// the password is read from stdin when not given, and the member is only updated the second time
	out.Reset()
	cmd := command{name: "staff password", email: "owner@example.com"}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := staffPassword(context.Background(), cfg, cmd, strings.NewReader("typed on the terminal\n"), &out); err != nil {
		t.Fatalf("stdin password: %v\n%s", err, out.String())
	}
	if !bytes.Contains(out.Bytes(), []byte("Temporary password")) || !bytes.Contains(out.Bytes(), []byte("has a temporary password")) {
		t.Fatalf("output: %s", out.String())
	}
}

func TestRun_AuditVerifySealsAndChecksTheChain(t *testing.T) {
	t.Setenv("DATABASE_URL", testpg.Migrated(t))
	for _, k := range []string{"AUTH_KEY", "TOKEN_SEED", "DATA_KEY", "DATA_KEYS", "IDENTITY_KEY", "VALKEY_ADDR", "DARAJA_CONSUMER_KEY"} {
		t.Setenv(k, "")
	}
	var out bytes.Buffer
	if err := run(context.Background(), command{name: "audit verify"}, &out); err == nil || !strings.Contains(err.Error(), "AUTH_KEY") {
		t.Fatalf("without the api's key: %v", err)
	}
	// a test key built here, so no key-shaped literal sits in the source
	fake := base64.StdEncoding.EncodeToString([]byte("not a real key, 32 bytes long..."))
	for k, v := range map[string]string{"AUTH_KEY": fake, "TOKEN_SEED": fake, "DATA_KEYS": "1:" + fake, "IDENTITY_KEY": fake,
		"VALKEY_ADDR": "valkey:6379", "TRUSTED_PROXY_HEADER": "none"} {
		t.Setenv(k, v)
	}
	if err := run(context.Background(), command{name: "audit verify"}, &out); err != nil {
		t.Fatalf("verify: %v\n%s", err, out.String())
	}
	var r struct {
		OK    bool  `json:"ok"`
		Links int64 `json:"links"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.OK {
		t.Fatalf("report %s: %v", out.String(), err)
	}
}
