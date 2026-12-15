"""Physical-draw rehearsal against the LOCAL stack (scripts/dev-backend.sh): staff, players, tickets, the ceremony.

Two draw officials and an auditor are invited by the local admin and sign in with two-step on (codes worked out from
the keys they enrol); six players are verified and topped up through the M-Pesa mock; the daily draw is switched to
physical, closed early (sandbox) and run end to end, typo, exception and set-aside included; then approval, both
verifiers, the players' view and the reconciliations. Everything goes through the APIs, as people would. Anything that
does not behave as docs/runbooks/physical-draws.md says is printed as HOLE.

    scripts/dev-backend.sh && python3 -I scripts/rehearse-physical-draw.py

Local only: it uses the compose stack's throwaway staff realm and test credentials. Never point it at a real API.
Two-step codes work once: wait a minute between runs.
"""
import base64, hashlib, hmac, json, os, struct, subprocess, sys, time, urllib.error, urllib.request, uuid

API = os.environ.get("API", "http://localhost:8080")
REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT = os.environ.get("OUT") or os.path.join(os.environ.get("TMPDIR", "/tmp"), "4draws-rehearsal")
os.makedirs(OUT, exist_ok=True)
if not API.startswith("http://localhost") and not API.startswith("http://127.0.0.1"):
    raise SystemExit("local stack only")
holes, log = [], open(os.path.join(OUT, "rehearsal.log"), "w")


def say(*a):
    msg = " ".join(str(x) for x in a)
    print(msg, flush=True)
    log.write(msg + "\n")
    log.flush()


def hole(msg):
    holes.append(msg)
    say("HOLE:", msg)


def call(method, path, token=None, body=None, key=None, raw=False):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(API + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if method != "GET":
        req.add_header("Idempotency-Key", key or str(uuid.uuid4()))
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            payload = r.read()
            return r.status, (payload if raw else (json.loads(payload) if payload else None)), dict(r.headers)
    except urllib.error.HTTPError as e:
        payload = e.read()
        try:
            return e.code, json.loads(payload), dict(e.headers)
        except Exception:
            return e.code, payload.decode(errors="replace"), dict(e.headers)


def ok(method, path, token=None, body=None, key=None, raw=False, want=(200, 201, 204)):
    st, b, h = call(method, path, token, body, key, raw)
    if not 200 <= st < 300:
        raise SystemExit(f"STOP {method} {path} -> {st} {b}")
    return b, h


def expect(what, method, path, token, body, status, slug=None):
    st, b, _ = call(method, path, token, body)
    t = b.get("type", "") if isinstance(b, dict) else ""
    if st != status or (slug and not t.endswith("/" + slug)):
        hole(f"{what}: expected {status} {slug or ''}, got {st} {b}")
    else:
        say(f"  refused as expected: {what} ({st} {slug or ''})")


def totp(secret, ahead=0):
    k = base64.b32decode(secret + "=" * (-len(secret) % 8))
    h = hmac.new(k, struct.pack(">Q", int(time.time()) // 30 + ahead), hashlib.sha1).digest()
    o = h[-1] & 15
    return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000)


# ---------------------------------------------------------------------------------------------------------------
say("== 1. Staff: two draw officials and an auditor, invited by an admin, signed in with two-step on")
admin = subprocess.run([os.path.join(REPO, "scripts/seed-staff.sh"), "token", "ada"], capture_output=True, text=True, cwd=REPO).stdout.strip()
if not admin:
    raise SystemExit("no admin token")
TEMP, FINAL = "-".join(["rehearsal", "temporary", "nairobi", "2026"]), "-".join(["rehearsal", "own", "mombasa", "2026"])  # local only
people = {"achieng": ("Achieng Odhiambo", ["staff", "draw_official"]), "baraka": ("Baraka Mwangi", ["staff", "draw_official"]),
          "chebet": ("Chebet Kiprono", ["auditor"])}
tok = {}
for user, (name, roles) in people.items():
    email = f"{user}@staff.local"
    st, b, _ = call("POST", "/v1/staff/members", admin, {"email": email, "name": name, "roles": roles, "password": TEMP})
    if st not in (201, 409):
        raise SystemExit(f"invite {user}: {st} {b}")
    for attempt in range(3):
        st, s, _ = call("POST", "/v1/staff/session", None, {"provider": "password", "email": email, "password": TEMP})
        if st not in (200, 201):
            st, s, _ = call("POST", "/v1/staff/session", None, {"provider": "password", "email": email, "password": FINAL})
        if st in (200, 201):
            break
        say(f"  sign-in {user} attempt {attempt}: {st} {s}")
        time.sleep(2)
    t = s["token"]
    me, _ = ok("GET", "/v1/staff/me", t)
    if me.get("must_change_password"):
        ok("PUT", "/v1/staff/password", t, {"current_password": TEMP, "new_password": FINAL})
        _, s, _ = call("POST", "/v1/staff/session", None, {"provider": "password", "email": email, "password": FINAL})
        t = s["token"]
        if not s["member"].get("has_password"):
            hole(f"{user}: the session says has_password=false for a member who signed in with a password")
        me, _ = ok("GET", "/v1/staff/me", t)
    keyfile = os.path.join(OUT, f"totp-{user}")
    if me.get("two_step") == "enrol":
        sec, _ = ok("POST", "/v1/staff/two-step", t, {})
        open(keyfile, "w").write(sec["secret"])
    if me.get("two_step") in ("enrol", "code"):
        secret = open(keyfile).read()
        for ahead in (0, 1, 2):
            st, _, _ = call("POST", "/v1/staff/two-step/code", t, {"code": totp(secret, ahead)})
            if st == 200:
                break
        else:
            raise SystemExit(f"two-step refused for {user}")
    me, _ = ok("GET", "/v1/staff/me", t)
    tok[user] = t
    say(f"  {name}: roles {me['roles']}, two-step {me.get('two_step', 'done')}")
A, B, C = tok["achieng"], tok["baraka"], tok["chebet"]
expect("an auditor records a number", "POST", "/v1/staff/physical/draws/00000000-0000-7000-8000-000000000000/selections", C, {"number": "000001"}, 403, "forbidden")
expect("an admin (not a draw official) authorises", "POST", "/v1/staff/physical/draws/00000000-0000-7000-8000-000000000000/authorise", admin, {}, 403, "forbidden")

# ---------------------------------------------------------------------------------------------------------------
say("== 2. The admin sets the daily draw to physical")
ok("PUT", "/v1/staff/physical/methods/daily", admin, {"method": "physical", "reason": "rehearsal of the physical draw"})
methods, _ = ok("GET", "/v1/staff/physical/methods", C)
say("  methods:", methods["current"])
up, _ = ok("GET", "/v1/draws/upcoming")
daily = [d for d in (up["draws"] if isinstance(up, dict) else up) if d["draw_type"] == "daily"][0]
say(f"  today's daily draw: {daily.get('draw_id') or '(none yet)'} method {daily['selection_method']}")
# today's daily draw may already be open as drand (the worker opens it): it keeps its method; close it early so that
# tickets bought next enter tomorrow's, which opens physical
if daily["selection_method"] == "drand" and daily.get("draw_id"):
    say("  today's daily draw opened before the switch and stays drand (by design); it will be closed early below")

# ---------------------------------------------------------------------------------------------------------------
say("== 3. Players: six, identity verified, topped up through the M-Pesa mock")
kim = subprocess.run([os.path.join(REPO, "scripts/seed-staff.sh"), "token", "kim"], capture_output=True, text=True, cwd=REPO).stdout.strip()
players = []
run = int(time.time()) % 900 + 100  # fresh identities per run: reruns never collide with earlier ones
for i in range(6):
    msisdn = f"0713{run}{i:03d}"
    creds = {"first_name": ["Amani", "Bahati", "Chausiku", "Daudi", "Eshe", "Faraji"][i], "second_name": "Rehearsal", "national_id": f"4{run}{i:04d}", "date_of_birth": "1990-05-17",
             "adult_declaration": True, "msisdn": msisdn, "email": f"rehearsal{run}-{i}@example.com", "password": " ".join(["correct", "horse", "battery"]),
             "device": {"platform": "web"}}
    st, b, _ = call("POST", "/v1/auth/signup", None, creds)
    if st != 201:
        st, b, _ = call("POST", "/v1/auth/login", None, creds)
    if "access_token" not in b:
        raise SystemExit(f"player {i}: {st} {b}")
    t = b["access_token"]
    kyc, _ = ok("GET", "/v1/kyc", t)
    if kyc["status"] != "verified":
        if kyc["status"] != "manual_review":
            ok("POST", "/v1/kyc", t, {"national_id": f"4{run}{i:04d}", "full_name": ["Amani", "Bahati", "Chausiku", "Daudi", "Eshe", "Faraji"][i] + " Rehearsal", "date_of_birth": "1990-05-17"})
        pend, _ = ok("GET", "/v1/staff/kyc/pending", kim)
        uid = [s["user_id"] for s in pend["submissions"] if s["msisdn"] == "254" + msisdn[1:]][0]
        ok("POST", f"/v1/staff/kyc/{uid}/approve", kim, {"reason": "rehearsal"})
    w, _ = ok("GET", "/v1/wallet", t)
    if w["balance_kes"] < 300:
        p, _ = ok("POST", "/v1/payments/topups", t, {"amount_kes": 500})
        for _ in range(60):
            s, _ = ok("GET", f"/v1/payments/{p['id']}", t)
            if s["status"] == "credited":
                break
            time.sleep(1)
        else:
            hole(f"player {i}: top-up not credited")
    players.append({"i": i, "token": t, "msisdn": msisdn, "creds": creds})
say(f"  {len(players)} players ready")

# the daily draw tickets enter now (as the raffle board shows it): if it opened before the switch it is drand; close it
# early (sandbox) so the next tickets open a physical one
board, _ = ok("GET", "/v1/staff/raffle/daily", admin)
if board.get("selection_method") != "physical":
    if board["tickets"] == 0:
        ok("POST", "/v1/tickets", players[0]["token"], {"quantity": 1})
    d, _ = ok("POST", "/v1/staff/raffle/daily/draw-now", admin, {})
    say(f"  closed the drand daily draw early: {d['id']} ({d['status']}, method {d.get('selection_method')})")
up, _ = ok("GET", "/v1/draws/upcoming")
daily = [d for d in (up["draws"] if isinstance(up, dict) else up) if d["draw_type"] == "daily"][0]
say(f"  upcoming daily: {daily['period_start']} {daily['selection_method']}")

say("== 4. Tickets: each player buys 1 to 3; the daily entry numbers come at payment")
bought = {}
for p in players:
    q = [3, 1, 2, 1, 2, 1][p["i"]]
    r, _ = ok("POST", "/v1/tickets", p["token"], {"quantity": q})
    for t in r["tickets"]:
        d = [x for x in t["draws"] if x["draw_type"] == "daily"][0]
        if d.get("selection_method") != "physical" or not d.get("entry_ref"):
            hole(f"ticket {t['ticket_number']}: daily participation {d}")
        bought.setdefault(p["i"], []).append((t["id"], t["ticket_number"], d.get("entry_ref")))
        say(f"  player {p['i']}: ticket {t['ticket_number']} daily entry {d.get('entry_ref')} ({d.get('selection_method')})")
refs = [e for lst in bought.values() for (_, _, e) in lst]
if len(set(refs)) != len(refs):
    hole(f"duplicate entry numbers {refs}")
# a refund leaves a gap (player 4's second ticket)
gap_ticket, _, gap_ref = bought[4][1]
ok("POST", f"/v1/staff/tickets/{gap_ticket}/refund", admin, {"reason": "rehearsal: refund leaves a gap"})
say(f"  refunded entry {gap_ref}: its number stays unused")

# ---------------------------------------------------------------------------------------------------------------
say("== 5. Close the physical draw (sandbox draw now) and verify its manifest")
d, _ = ok("POST", "/v1/staff/raffle/daily/draw-now", admin, {})
DID = d["id"]
base = f"/v1/staff/physical/draws/{DID}"
say(f"  draw {d['reference']} {d['status']} method {d['selection_method']} entries {d['entries']} seed {d.get('seed_commit')} round {d.get('drand_round')}")
if d["selection_method"] != "physical" or d.get("seed_commit") or d.get("drand_round"):
    hole("the closed draw is not a clean physical draw")
expect("printing before the manifest is verified", "POST", base + "/batches", A, {"slips_per_page": 10}, 409, "manifest-unverified")
m, _ = ok("POST", base + "/manifest/verify", A, {})
say(f"  manifest {m['manifest_hash'][:16]}… {m['entry_count']} entries {m['first_no']}..{m['last_no']} verified={m['verified']}")
if gap_ref and int(gap_ref) in range(m["first_no"], m["last_no"] + 1):
    reg, _ = ok("GET", base + f"/register?entry_no={int(gap_ref)}", C)
    if reg["entries"]:
        hole(f"the refunded entry {gap_ref} is in the manifest")
mf, _ = ok("GET", base + "/manifest", C, raw=True)
if hashlib.sha256(mf).hexdigest() != m["manifest_hash"]:
    hole("the manifest download does not hash to the manifest hash")

# ---------------------------------------------------------------------------------------------------------------
say("== 6. Print: generate, download once, print, count (a discrepancy then a recount), second-official approval")
b, _ = ok("POST", base + "/batches", A, {"slips_per_page": 8})
say(f"  batch {b['reference']} {b['slip_count']} slips, {b['pdf_pages']} pages, sha {b['pdf_sha256'][:16]}…, sandbox={b['sandbox']}")
pdf, h = ok("GET", f"/v1/staff/physical/batches/{b['id']}/pdf", A, raw=True)
open(os.path.join(OUT, b["filename"]), "wb").write(pdf)
if hashlib.sha256(pdf).hexdigest() != b["pdf_sha256"]:
    hole("the downloaded PDF does not hash to the recorded value")
txt = subprocess.run(["pdftotext", "-layout", os.path.join(OUT, b["filename"]), "-"], capture_output=True, text=True).stdout
nums = sorted({w for w in txt.split() if w.isdigit() and len(w) == 6})
reg, _ = ok("GET", base + "/register?limit=500", C)
want = sorted(e["entry_ref"] for e in reg["entries"])
if nums != want:
    hole(f"the PDF's numbers {nums} are not the register's {want}")
else:
    say(f"  pdftotext reads exactly the {len(nums)} register numbers")
for leak in [p["msisdn"] for p in players] + [t for lst in bought.values() for (_, t, _) in lst]:
    if leak in txt or leak.replace("0", "254", 1) in txt:
        hole(f"the PDF contains {leak}")
expect("authorising before the paper is reconciled", "POST", base + "/authorise", A, {}, 409, "not-ready")
ok("POST", f"/v1/staff/physical/batches/{b['id']}/printed", A, {"printed_count": b["slip_count"]})
expect("downloading again after printing", "GET", f"/v1/staff/physical/batches/{b['id']}/pdf", A, None, 409, "batch-state")
c, _ = ok("POST", f"/v1/staff/physical/batches/{b['id']}/count", A, {"counted": b["slip_count"] - 1, "missing": 1, "damaged": 0, "extra": 0,
                                                                      "note": "one slip under the guillotine"})
say(f"  first count: {c['status']}")
ok("POST", f"/v1/staff/physical/batches/{b['id']}/count", A, {"counted": b["slip_count"], "missing": 0, "damaged": 0, "extra": 0, "note": "found it"})
expect("the counting official approves the batch", "POST", f"/v1/staff/physical/batches/{b['id']}/approve", A, {}, 409, "two-person-rule")
ok("POST", f"/v1/staff/physical/batches/{b['id']}/approve", B, {})

# ---------------------------------------------------------------------------------------------------------------
say("== 7. Drum: prepared, witnessed; two authorisations; start")
expect("a drum with the wrong count", "POST", base + "/prepare", A, {"location": "Studio", "drum_ref": "DRUM-01", "slips_in_drum": b["slip_count"] + 1}, 409, "slip-count")
ok("POST", base + "/prepare", A, {"location": "4draws studio, Nairobi", "drum_ref": "DRUM-01 (clear acrylic)", "slips_in_drum": b["slip_count"], "note": "seal 0042; camera 1"})
expect("the preparer witnesses their own preparation", "POST", base + "/prepare-witness", A, {}, 409, "two-person-rule")
ok("POST", base + "/prepare-witness", B, {})
ok("POST", base + "/authorise", A, {})
expect("the same official authorises twice", "POST", base + "/authorise", A, {}, 409, "already-signed")
dd, _ = ok("POST", base + "/authorise", B, {})
say(f"  draw status after two authorisations: {dd['status']}")
expect("recording before the session starts", "POST", base + "/selections", A, {"number": want[0]}, 409, "session-state")
ok("POST", base + "/start", A, {})

# ---------------------------------------------------------------------------------------------------------------
say("== 8. The ceremony")
owner = {}  # entry_ref -> player index
for i, lst in bought.items():
    for (_, _, e) in lst:
        owner[e] = i
owner.pop(gap_ref, None)
st, _ = ok("GET", base, A)
positions = st["positions"]
say(f"  prizes: {[(p['rank'], p['amount_kes']) for p in positions]}; players {st['players']}; entries {st['manifest']['entry_count']}")
expect("a number not in the draw", "POST", base + "/selections", A, {"number": "999999"}, 422, "no-such-entry")
expect("a malformed number", "POST", base + "/selections", A, {"number": "12"}, 400, "invalid-number")
expect("the refunded entry", "POST", base + "/selections", A, {"number": gap_ref}, 422, "no-such-entry")
won, order = set(), [e for e in want]
# draw order: the presenter's slips (fixed here: player 0's entries first, to force a set-aside)
p0 = [e for e in order if owner.get(e) == 0]
rest = [e for e in order if owner.get(e) != 0]
slips = p0[:2] + rest
step = 0
for e in slips:
    st, _ = ok("GET", base, A)
    if st["can_complete"] or not st.get("current_rank"):
        break
    step += 1
    key = f"slip-{DID}-{e}"
    if step == 3:
        # a typo by the recorder, rejected by the second official, then recorded right
        drawn = {x["entry_ref"] for x in st["selections"] if x["status"] != "rejected"}
        typo = next((x for x in want if x != e and x not in drawn and x not in slips[:step + 3]), None)
        if typo:
            r, _ = ok("POST", base + "/selections", A, {"number": typo}, key=f"typo-{DID}-{typo}")
            expect("the second official confirms a mistyped number", "POST", f"/v1/staff/physical/selections/{r['selection']['id']}/confirm", B, {"number": e}, 409, "mismatch")
            ok("POST", f"/v1/staff/physical/selections/{r['selection']['id']}/reject", B, {"reason": f"Achieng typed {typo}; the slip reads {e}"})
            say(f"  typo {typo} rejected by the second official")
    r, _ = ok("POST", base + "/selections", A, {"number": e}, key=key)
    again, _ = ok("POST", base + "/selections", A, {"number": e}, key=key)
    if again["selection"]["id"] != r["selection"]["id"]:
        hole("a retried record made a second selection")
    s = r["selection"]
    disp, _ = ok("GET", base + "/display", C)
    if any(p.get("entry_ref") == e for p in disp["positions"]):
        hole("the public display shows a number before its confirmation")
    expect("the recorder confirms their own record", "POST", f"/v1/staff/physical/selections/{s['id']}/confirm", A, {"number": e}, 409, "two-person-rule")
    if step == 2:
        # an exception while a record is pending: the session is held, a different official resolves it
        x, _ = ok("POST", base + "/exceptions", A, {"kind": "illegible", "announced_no": e, "selection_id": s["id"],
                                                     "description": "the presenter read the slip twice; the camera shows it clearly",
                                                     "witnesses": "Achieng, Baraka, Chebet", "evidence": "camera 1, 19:42"})
        expect("confirming while on hold", "POST", f"/v1/staff/physical/selections/{s['id']}/confirm", B, {"number": e}, 409, "session-state")
        expect("the reporter resolves their own exception", "POST", f"/v1/staff/physical/exceptions/{x['id']}/resolve", A,
               {"resolution": "selection_accepted", "note": "x"}, 409, "two-person-rule")
        ok("POST", f"/v1/staff/physical/exceptions/{x['id']}/resolve", B, {"resolution": "selection_accepted", "note": "legible on camera"})
        ok("POST", base + "/resume", A, {})
        say("  exception raised, resolved by the second official, resumed")
    cf, _ = ok("POST", f"/v1/staff/physical/selections/{s['id']}/confirm", B, {"number": e})
    pl = owner.get(e)
    say(f"  slip {e} (player {pl}): {cf['outcome']} rank {cf.get('rank')} confirmed")
    if cf["outcome"] == "winner":
        if pl in won:
            hole(f"player {pl} won twice")
        won.add(pl)
    elif pl not in won:
        hole(f"slip {e} set aside although player {pl} held no prize")
st, _ = ok("GET", base, A)
say(f"  can complete: {st['can_complete']}")
expect("publishing before completion (public certificate)", "GET", f"/v1/draws/{DID}/certificate", None, None, 409)
done, _ = ok("POST", base + "/complete", B, {})
say(f"  completed: {done['status']}, certificate {done['certificate_hash'][:16]}…")
pub, _ = ok("GET", f"/v1/draws/{DID}")
if pub["results"] or pub.get("certificate_hash"):
    hole("results are public before approval")
# a winner's ticket before approval
wi = next(iter(won))
mine, _ = ok("GET", "/v1/tickets", players[wi]["token"])
if '"won": true' in json.dumps(mine) or '"won":true' in json.dumps(mine):
    hole("a winner sees the prize before approval")

# ---------------------------------------------------------------------------------------------------------------
say("== 9. Approval, publication, verification, the players' view")
expect("an auditor approves", "POST", base + "/approve", C, {}, 403, "forbidden")
ok("POST", base + "/approve", A, {})
ap, _ = ok("POST", base + "/approve", B, {})
say(f"  status {ap['status']}")
pub, _ = ok("GET", f"/v1/draws/{DID}")
say(f"  public results: {[(r['rank'], r['amount_kes'], r['entry_no']) for r in pub['results']]}")
cert, h = ok("GET", f"/v1/draws/{DID}/certificate", raw=True)
open(os.path.join(OUT, "certificate.json"), "wb").write(cert)
if hashlib.sha256(cert).hexdigest() != {k.lower(): v for k, v in h.items()}.get("x-certificate-sha256"):
    hole("the certificate does not hash to its header")
for p in players:
    if p["msisdn"][1:] in cert.decode() or p["creds"]["email"] in cert.decode():
        hole("the certificate names a player")
v, _ = ok("GET", base + "/verify", C)
for chk in v["checks"]:
    if not chk["ok"]:
        hole(f"verification failed: {chk}")
say(f"  server verification ok={v['ok']} published={v['published']} ({len(v['checks'])} checks)")
open(os.path.join(OUT, "manifest.txt"), "wb").write(mf)
r = subprocess.run(["go", "run", "./tools/verifier", "draw", "-certificate", os.path.join(OUT, "certificate.json"), "-hash", pub["certificate_hash"],
                    "-manifest", os.path.join(OUT, "manifest.txt"), "-pdf", os.path.join(OUT, b["filename"])],
                   capture_output=True, text=True, cwd=REPO)
say("  independent verifier:", (r.stdout + r.stderr).strip().replace("\n", "\n    "))
if r.returncode:
    hole("the independent verifier refused the certificate")
for i in sorted(won):
    t, _ = ok("GET", "/v1/tickets", players[i]["token"])
    hits = [(x["ticket_number"], d["entry_ref"], d["prize_rank"], d["prize_kes"]) for x in t["tickets"] for d in x["draws"]
            if d["draw_type"] == "daily" and d.get("won")]
    say(f"  player {i} sees: {hits}")
    if not hits:
        hole(f"winner {i} does not see the prize")
rec, _ = ok("POST", "/v1/staff/draws/reconcile", B, {})
say(f"  draw reconciliation ok={rec.get('ok')}")
if not rec.get("ok"):
    hole(f"draw reconciliation not clean: {rec}")
act, _ = ok("GET", "/v1/staff/activity?limit=100", admin)
acts = {}
for a in act.get("events", act.get("entries", [])):
    if str(a.get("action", "")).startswith("draws."):
        acts[a["action"]] = acts.get(a["action"], 0) + 1
say("  audit actions:", acts)

say("\n== HOLES" if holes else "\n== No holes found")
for h_ in holes:
    say(" -", h_)
