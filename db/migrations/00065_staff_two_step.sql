-- +goose Up
-- Two-step sign-in for staff (ADR 0047): a time-based code from an authenticator app after the password, Google or
-- Apple. The secret is encrypted with the deployment's keyring (bound to the member's id); totp_enrolled_at is set once
-- the member has typed a first code, and totp_last_step stops a code being used twice. A session counts only once its
-- second step is done (mfa_at).
ALTER TABLE staff.members
  ADD COLUMN totp_secret      bytea,
  ADD COLUMN totp_enrolled_at timestamptz,
  ADD COLUMN totp_last_step   bigint NOT NULL DEFAULT 0,
  ADD CONSTRAINT members_enrolled_has_secret CHECK (totp_enrolled_at IS NULL OR totp_secret IS NOT NULL);
ALTER TABLE staff.sessions ADD COLUMN mfa_at timestamptz;

-- +goose Down
ALTER TABLE staff.sessions DROP COLUMN mfa_at;
ALTER TABLE staff.members DROP CONSTRAINT members_enrolled_has_secret,
  DROP COLUMN totp_last_step, DROP COLUMN totp_enrolled_at, DROP COLUMN totp_secret;
