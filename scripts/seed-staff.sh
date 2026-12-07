#!/usr/bin/env bash
# Seeds the local back office's staff (ADR 0019): signs in as ada, the first admin (STAFF_BOOTSTRAP_ADMIN in compose),
# through the local staff realm, and invites the realm's test staff with their role (admin or staff) and the local
# password local-dev-staff-2026 (temporary: the back office asks for a new one at the first sign-in). Safe to run
# again: members that exist are left as they are. Local only: the realm and these passwords exist only in compose.
#
#   scripts/seed-staff.sh                 seed
#   scripts/seed-staff.sh token <user>    print a back-office session token for a local staff member (for curl/e2e)
#   scripts/seed-staff.sh two-step <user> <token>   pass the second step of a session opened some other way
#
# Every staff session passes two-step sign-in (ADR 0047): the first session of a member sets up an authenticator whose
# key is kept in $TOTP_DIR (local only), and each session after gives a code worked out from it.
set -euo pipefail
API=${API:-http://localhost:8080}
REALM=http://localhost:8081/realms/lottery-staff
TOTP_DIR=${TOTP_DIR:-${TMPDIR:-/tmp}/4draws-staff-totp}

# totp <base32 key> <steps ahead>: the authenticator's code (RFC 6238, as internal/platform/totp)
totp() {
  python3 -c 'import base64,hmac,hashlib,struct,sys,time
k=base64.b32decode(sys.argv[1]+"="*(-len(sys.argv[1])%8)); s=int(time.time())//30+int(sys.argv[2])
h=hmac.new(k,struct.pack(">Q",s),hashlib.sha1).digest(); o=h[-1]&15
print("%06d"%((struct.unpack(">I",h[o:o+4])[0]&0x7fffffff)%1000000))' "$1" "$2"
}

# second_step <user> <token>: sets up the authenticator at a member's first session, else gives a code from it
second_step() {
  local state key ahead code
  state=$(curl -fsS "$API/v1/staff/me" -H "Authorization: Bearer $2" | jq -r '.two_step // "done"')
  mkdir -p "$TOTP_DIR"
  case "$state" in
    done) return 0 ;;
    enrol)
      key=$(curl -fsS -X POST "$API/v1/staff/two-step" -H "Authorization: Bearer $2" -H 'Content-Type: application/json' \
        -H "Idempotency-Key: seed-2step-$1-$(date +%s%N)" -d '{}' | jq -r .secret)
      printf '%s' "$key" > "$TOTP_DIR/$1" ;;
    code)
      [ -s "$TOTP_DIR/$1" ] || { echo "$1 has two-step sign-in set up but no key in $TOTP_DIR: reset it (lotteryctl staff password)" >&2; exit 1; }
      key=$(cat "$TOTP_DIR/$1") ;;
  esac
  # a code works once: a session right after another one takes the next step's code
  for ahead in 0 1; do
    code=$(totp "$key" "$ahead")
    [ "$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$API/v1/staff/two-step/code" -H "Authorization: Bearer $2" \
      -H 'Content-Type: application/json' -H "Idempotency-Key: seed-code-$1-$(date +%s%N)" -d "{\"code\":\"$code\"}")" = 200 ] && return 0
  done
  echo "two-step sign-in for $1 was refused" >&2
  exit 1
}

# session <user>: the local realm's ID token for user (password grant, local-only client), exchanged for a session
# that then passes its second step
session() {
  local id tok
  id=$(curl -fsS -d client_id=lottery-e2e -d grant_type=password -d scope=openid -d "username=$1" -d password=local-dev-staff \
    "$REALM/protocol/openid-connect/token" | jq -r .id_token)
  tok=$(curl -fsS -X POST "$API/v1/staff/session" -H 'Content-Type: application/json' -H "Idempotency-Key: seed-$1-$(date +%s%N)" \
    -d "{\"provider\":\"dev\",\"id_token\":\"$id\",\"nonce\":\"\"}" | jq -r .token)
  second_step "$1" "$tok"
  printf '%s\n' "$tok"
}

if [ "${1:-}" = two-step ]; then
  second_step "${2:?usage: $0 two-step <user> <token>}" "${3:?usage: $0 two-step <user> <token>}"
  exit 0
fi

if [ "${1:-}" = token ]; then
  session "${2:?usage: $0 token <user>}"
  exit 0
fi

admin=$(session ada)
invite() { # invite <user> <name> <admin|staff>
  local code
  code=$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$API/v1/staff/members" -H "Authorization: Bearer $admin" \
    -H 'Content-Type: application/json' -H "Idempotency-Key: seed-invite-$1" \
    -d "{\"email\":\"$1@staff.local\",\"name\":\"$2\",\"roles\":[\"$3\"],\"password\":\"local-dev-staff-2026\"}")
  case "$code" in 201|409) ;; *) echo "inviting $1 failed ($code)" >&2; exit 1 ;; esac
}
invite alice Alice admin
invite bob Bob staff
invite kim Kim staff
invite paula Paula staff
invite otis Otis staff
invite tara Tara staff
invite tom Tom staff
invite sam Sam staff
echo "Staff seeded: ada and alice (admin), bob, kim, paula, otis, tara, tom, sam (staff); password local-dev-staff-2026 (temporary)."
