# Changelog

## [1.16.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.15.0...v1.16.0) (2026-12-18)


### Features

* **tickets:** every raffle number names its draw and period ([#91](https://github.com/itsivali/4draws-lottery-platform/issues/91)) ([56a29df](https://github.com/itsivali/4draws-lottery-platform/commit/56a29dfe72d0b2b49616285a793aafb80e01e8f5))

## [1.15.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.14.0...v1.15.0) (2026-12-18)


### Features

* **alerts:** a prize nobody is paying warns after 3 days and pages after 10 ([#86](https://github.com/itsivali/4draws-lottery-platform/issues/86)) ([a45ce0d](https://github.com/itsivali/4draws-lottery-platform/commit/a45ce0d58f70d90c2ae1b765a72efd8c43802c6b))
* **mobile:** a bell for in-app notices and notification settings ([#88](https://github.com/itsivali/4draws-lottery-platform/issues/88)) ([5c35ae2](https://github.com/itsivali/4draws-lottery-platform/commit/5c35ae29ebab4eb3a28da2b9adae67a266b816d9))
* **notices:** in-app notices of raffle numbers, draws about to start and results ([#87](https://github.com/itsivali/4draws-lottery-platform/issues/87)) ([b1971ec](https://github.com/itsivali/4draws-lottery-platform/commit/b1971ec40e11a09b65b11b4c70ea13b7ec2553c8))

## [1.14.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.13.0...v1.14.0) (2026-12-18)


### Features

* **payments:** a daily check holds each day's M-Pesa money against the uploaded statements ([#82](https://github.com/itsivali/4draws-lottery-platform/issues/82)) ([bf09451](https://github.com/itsivali/4draws-lottery-platform/commit/bf09451cd24b7d2e924a690d52b69c465ad2d4be))

## [1.13.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.12.1...v1.13.0) (2026-12-17)


### Features

* **mobile:** the jackpot cards show the four amounts only ([#75](https://github.com/itsivali/4draws-lottery-platform/issues/75)) ([1dc116d](https://github.com/itsivali/4draws-lottery-platform/commit/1dc116ddb324bf49ec591fa9db050b0d16b14b79))

## [1.12.1](https://github.com/itsivali/4draws-lottery-platform/compare/v1.12.0...v1.12.1) (2026-12-17)


### Bug Fixes

* **privacy:** mask email addresses in the log-only mail sender, and fail the build on log keys that name personal data ([#70](https://github.com/itsivali/4draws-lottery-platform/issues/70)) ([8aeecc5](https://github.com/itsivali/4draws-lottery-platform/commit/8aeecc5d21b0c6f1e686b47a2fb01953a537c321))
* **tickets:** a refund takes the period locks before the ticket's, so it can no longer deadlock with a draw's freeze ([#71](https://github.com/itsivali/4draws-lottery-platform/issues/71)) ([80551ba](https://github.com/itsivali/4draws-lottery-platform/commit/80551baaac9f75cb5306b3c4d5fffad668239ed0))
* **tickets:** nothing on a ticket is cut off or runs off the screen at large text; tests that hold it ([#73](https://github.com/itsivali/4draws-lottery-platform/issues/73)) ([9a3356a](https://github.com/itsivali/4draws-lottery-platform/commit/9a3356a29fdfb6b9be24bd0e140bc93bc52baea3))

## [1.12.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.11.0...v1.12.0) (2026-12-17)


### Features

* **rg:** daily play-time limits, counted on the server, that stop play for the day ([#67](https://github.com/itsivali/4draws-lottery-platform/issues/67)) ([312db7d](https://github.com/itsivali/4draws-lottery-platform/commit/312db7d570052822fc56298a43cc47b1664df52d))

## [1.11.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.10.0...v1.11.0) (2026-12-17)


### Features

* **alerts:** page for the four-draw numbering and the physical draws' controls ([#66](https://github.com/itsivali/4draws-lottery-platform/issues/66)) ([9c78eb2](https://github.com/itsivali/4draws-lottery-platform/commit/9c78eb233324cafc7f5440134f3555c3f5f1ac18))
* **tickets:** a ticket that says only what its numbers are, and where each of its draws stands ([#64](https://github.com/itsivali/4draws-lottery-platform/issues/64)) ([f929351](https://github.com/itsivali/4draws-lottery-platform/commit/f9293513e659ccbcf6ba3976e5b87cb9de7d5f24))

## [1.10.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.9.0...v1.10.0) (2026-12-17)


### Bug Fixes

* **draws:** close the acceptance-matrix gaps: a duplicate selection holds the draw, prizes paid in the run, clean exhaustion, public verifier parity ([#62](https://github.com/itsivali/4draws-lottery-platform/issues/62)) ([e98e4e9](https://github.com/itsivali/4draws-lottery-platform/commit/e98e4e90274cf7275a921ff1acdbaaa895c6d93f))

## [1.9.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.8.0...v1.9.0) (2026-12-17)


### Features

* **draws:** four-draw numbering policy enforced by the server, and a readiness check on the persisted draws ([#59](https://github.com/itsivali/4draws-lottery-platform/issues/59)) ([05f6855](https://github.com/itsivali/4draws-lottery-platform/commit/05f68557bb438d5339c44c31db25a17a6fc9a5e7))

## [1.8.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.7.0...v1.8.0) (2026-12-16)


### Features

* **draws:** a physical draw can fall back to the digital pick, decided by two officials ([#56](https://github.com/itsivali/4draws-lottery-platform/issues/56)) ([e408e2f](https://github.com/itsivali/4draws-lottery-platform/commit/e408e2f7917e64dfd7e6fa4e72768db136ad8ff6))

## [1.7.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.6.0...v1.7.0) (2026-12-16)


### Features

* **tickets:** four different raffle numbers on every ticket, and a ticket that leads with them ([#54](https://github.com/itsivali/4draws-lottery-platform/issues/54)) ([3274c4d](https://github.com/itsivali/4draws-lottery-platform/commit/3274c4d80c304ae311e8901f22b2c7907b879063))

## [1.6.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.5.0...v1.6.0) (2026-12-16)


### Features

* **tickets:** an official raffle ticket — its number, when it was bought, what it gave each jackpot and its four draw entries ([#52](https://github.com/itsivali/4draws-lottery-platform/issues/52)) ([370b224](https://github.com/itsivali/4draws-lottery-platform/commit/370b224fc9bed40eadb18f11fa370be0f5c8a48e))

## [1.5.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.4.0...v1.5.0) (2026-12-15)


### Features

* **backoffice:** the split calculator takes percentages and works out the shillings ([#49](https://github.com/itsivali/4draws-lottery-platform/issues/49)) ([c58f161](https://github.com/itsivali/4draws-lottery-platform/commit/c58f161f3852f0105cc3208970f5cd6f2d8edb5d))
* **mobile:** players see what each ticket adds to each jackpot ([#48](https://github.com/itsivali/4draws-lottery-platform/issues/48)) ([e74b1be](https://github.com/itsivali/4draws-lottery-platform/commit/e74b1be272cd5eab34d8fa1b73f008081a6fc54d))


### Bug Fixes

* **deps:** semver 6.3.2 in the back office's build tools ([#50](https://github.com/itsivali/4draws-lottery-platform/issues/50)) ([27a9fd8](https://github.com/itsivali/4draws-lottery-platform/commit/27a9fd8563e23f24b3389abae77c77e2dc0bae6b))

## [1.4.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.3.0...v1.4.0) (2026-12-15)


### Features

* **security:** Cloudflare Turnstile on sign-up, sign-in and password resets ([#37](https://github.com/itsivali/4draws-lottery-platform/issues/37)) ([17c2261](https://github.com/itsivali/4draws-lottery-platform/commit/17c226160cb72fa1b7eb897db38ca19d3acb036f))

## [1.3.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.2.0...v1.3.0) (2026-12-15)


### Features

* **backoffice:** physical draws on the Raffle page, a full-screen draw room and a public display (ADR 0060) ([0d73851](https://github.com/itsivali/4draws-lottery-platform/commit/0d7385176c655ffbabb4cfefd39bba5c7626a197))
* **draws:** presenter-led physical draws: entry numbers at payment, frozen manifests, slip PDFs, two-official selections, certificate and verifier (ADR 0060) ([ba669df](https://github.com/itsivali/4draws-lottery-platform/commit/ba669df0d4d1bd4bc354cda3e1359294192bb606))
* **mobile:** each ticket shows its draw-entry number in every draw; physical results only once approved (ADR 0060) ([74fe64a](https://github.com/itsivali/4draws-lottery-platform/commit/74fe64a0733ec27f03729204f8a66c7cf5f260bf))
* **sandbox:** an admin can confirm a test account's phone in sandbox mode (ADR 0052) ([50ae2c7](https://github.com/itsivali/4draws-lottery-platform/commit/50ae2c7dba6fb0c9c6643e7fe431bef9225baa8f))


### Bug Fixes

* **api:** publish only the public contract; cap staff two-step code guesses per hour ([#34](https://github.com/itsivali/4draws-lottery-platform/issues/34)) ([61af90b](https://github.com/itsivali/4draws-lottery-platform/commit/61af90bd6bfacad3699c4d2cda94040d6e8d2f82))
* **draws:** five holes found by the end-to-end physical-draw rehearsal, and scripts/rehearse-physical-draw.py ([1bcf6b0](https://github.com/itsivali/4draws-lottery-platform/commit/1bcf6b07323d4dc399d6fe3831f4a179a375781e))
* **mail:** no sender, recipient or subject can add a header ([#41](https://github.com/itsivali/4draws-lottery-platform/issues/41)) ([03e2b27](https://github.com/itsivali/4draws-lottery-platform/commit/03e2b276a9e56f4243bed11e4cabc995375c7a61))

## [1.2.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.1.0...v1.2.0) (2026-12-11)


### Features

* **tickets:** buy tickets with M-Pesa in one step; the payment and the ticket in one transaction (ADR 0057) ([#29](https://github.com/itsivali/4draws-lottery-platform/issues/29)) ([452c3a7](https://github.com/itsivali/4draws-lottery-platform/commit/452c3a7))
* **tickets:** a charity share of every ticket and the company-heavy split (ADR 0058) ([#30](https://github.com/itsivali/4draws-lottery-platform/issues/30)) ([6b51b25](https://github.com/itsivali/4draws-lottery-platform/commit/6b51b25))
* **tickets:** ticket numbers that carry the hour they were issued; My tickets redesigned around each ticket's four draws (ADR 0059) ([#31](https://github.com/itsivali/4draws-lottery-platform/issues/31)) ([e76bf3b](https://github.com/itsivali/4draws-lottery-platform/commit/e76bf3b))


### Bug Fixes

* **payments:** Go 1.27.5 and golang.org/x/net 0.64 for GO-2026-7037 to GO-2026-7052 ([#29](https://github.com/itsivali/4draws-lottery-platform/issues/29)) ([452c3a7](https://github.com/itsivali/4draws-lottery-platform/commit/452c3a7))
* **payments:** no deadlock between an M-Pesa ticket credit and a purchase from the wallet ([#29](https://github.com/itsivali/4draws-lottery-platform/issues/29)) ([452c3a7](https://github.com/itsivali/4draws-lottery-platform/commit/452c3a7))

## [1.1.0](https://github.com/itsivali/4draws-lottery-platform/compare/v1.0.0...v1.1.0) (2026-12-11)


### Features

* a tamper-evident audit log (ADR 0048) ([#13](https://github.com/itsivali/4draws-lottery-platform/issues/13)) ([e944084](https://github.com/itsivali/4draws-lottery-platform/commit/e9440842017bbe847dfa665998e6e2d360e7bbf9))
* **alerts:** Telegram alerts, chat-aware webhooks with retries and signatures, a test button; a calmer Alerts counter (ADR 0056) ([#24](https://github.com/itsivali/4draws-lottery-platform/issues/24)) ([290964c](https://github.com/itsivali/4draws-lottery-platform/commit/290964c6dfd8faf7a0985b128fa37cadac3c33c6))
* complaints and disputes (ADR 0050) ([#16](https://github.com/itsivali/4draws-lottery-platform/issues/16)) ([09ced83](https://github.com/itsivali/4draws-lottery-platform/commit/09ced833b1ff63c9db38b25e9d98ce03b03c79aa))
* **deploy:** redirect tajirika.co.ke to the same path on 4draws.co.ke ([#26](https://github.com/itsivali/4draws-lottery-platform/issues/26)) ([74c1b36](https://github.com/itsivali/4draws-lottery-platform/commit/74c1b3633f3932fd396e7a6ae033b21d475ee63b))
* loss limits and reality-check reminders (ADR 0046) ([#11](https://github.com/itsivali/4draws-lottery-platform/issues/11)) ([6a5e8f1](https://github.com/itsivali/4draws-lottery-platform/commit/6a5e8f16c7ffba025b06ea291b9e7a8ef9b464e1))
* numbered raffle tickets and four progressive jackpots replace the wheel (ADR 0043, 0044) ([#7](https://github.com/itsivali/4draws-lottery-platform/issues/7)) ([f630292](https://github.com/itsivali/4draws-lottery-platform/commit/f630292f06dca39d32fd05e30dee3f045e2d55ed))
* **payments:** re-register the paybill addresses from the back office ([#25](https://github.com/itsivali/4draws-lottery-platform/issues/25)) ([559f8e0](https://github.com/itsivali/4draws-lottery-platform/commit/559f8e09b0562f750a31e373089e463c5d5e8432))
* spending limits on tickets beside deposit limits (ADR 0045) ([#10](https://github.com/itsivali/4draws-lottery-platform/issues/10)) ([8e84e3c](https://github.com/itsivali/4draws-lottery-platform/commit/8e84e3ca1a7663b1e5a4f06ec53548534c89e448))
* the compliance register (ADR 0049) ([#15](https://github.com/itsivali/4draws-lottery-platform/issues/15)) ([1f2dc7c](https://github.com/itsivali/4draws-lottery-platform/commit/1f2dc7c25c30ee00d6924cb076a177dbe1af2c01))
* the regulator boundary (ADR 0051) ([#17](https://github.com/itsivali/4draws-lottery-platform/issues/17)) ([977e0a7](https://github.com/itsivali/4draws-lottery-platform/commit/977e0a74d3be1f0bfae4a4ac98cc4f860215b204))
* two-step sign-in for staff (ADR 0047) ([#12](https://github.com/itsivali/4draws-lottery-platform/issues/12)) ([3f082f5](https://github.com/itsivali/4draws-lottery-platform/commit/3f082f5212f8114a6b331bfa8c82857ccc144b85))


### Bug Fixes

* **backoffice:** admins can grant the jackpot manager role (ADR 0044) ([#9](https://github.com/itsivali/4draws-lottery-platform/issues/9)) ([3fa5ba9](https://github.com/itsivali/4draws-lottery-platform/commit/3fa5ba9acadf0e210849f6984ec754a1a9c3cad3))
* **payments:** KES 50 minimum; the app says why a top-up failed; page when M-Pesa answers no prompts ([#14](https://github.com/itsivali/4draws-lottery-platform/issues/14)) ([b7383db](https://github.com/itsivali/4draws-lottery-platform/commit/b7383db8984a3012ab93488e7459593b8badcaff))

## 1.0.0 (2026-11-27)


### Features

* a player's copy of their data, emailed as a readable report (ADR 0038) ([#150](https://github.com/itsivali/4draws-lottery-platform/issues/150)) ([93bce41](https://github.com/itsivali/4draws-lottery-platform/commit/93bce4161981bfe7a7d33d4bceefd1083a92cf58))
* a top-up cooldown the app counts down; a quicker wheel with numbers before the spin and lights that move ([#104](https://github.com/itsivali/4draws-lottery-platform/issues/104)) ([0d02138](https://github.com/itsivali/4draws-lottery-platform/commit/0d02138473054c176ab383ef465a8b5400de5185))
* **account:** players without names add them from the account; the account is a profile with devices and sign-in methods ([#112](https://github.com/itsivali/4draws-lottery-platform/issues/112)) ([106df19](https://github.com/itsivali/4draws-lottery-platform/commit/106df19b10e5227f110c770d774227175108cc21))
* **alerts:** money that needs a person and the platform's health reach people in time; the Alerts page explains every alert (ADR 0025) ([#115](https://github.com/itsivali/4draws-lottery-platform/issues/115)) ([cc85290](https://github.com/itsivali/4draws-lottery-platform/commit/cc852908cdffda675aff5581288471b776bb603d))
* **api:** a home page at / and the contract at /openapi.yaml ([#5](https://github.com/itsivali/4draws-lottery-platform/issues/5)) ([cf6a201](https://github.com/itsivali/4draws-lottery-platform/commit/cf6a201ab372c32872c7fd1ddbe3b3fc4fff0af6))
* **api:** v1 auth, kyc and responsible-gaming endpoints with openapi contract ([#17](https://github.com/itsivali/4draws-lottery-platform/issues/17)) ([bd82200](https://github.com/itsivali/4draws-lottery-platform/commit/bd82200934ce7fb650976b88e7994bd01cb050e1))
* **api:** wallet, account and top-up reads, account closure and cors for player clients ([#40](https://github.com/itsivali/4draws-lottery-platform/issues/40)) ([817b341](https://github.com/itsivali/4draws-lottery-platform/commit/817b341e190fe123ed77da3decfb8ce693d9bae0))
* **api:** wire v1 into cmd/api with river-backed kyc, managed-postgres migrations and trusted-proxy config ([#19](https://github.com/itsivali/4draws-lottery-platform/issues/19)) ([c10fece](https://github.com/itsivali/4draws-lottery-platform/commit/c10feceaac0b57bdf1bb4b908eb8f9439864fde9))
* **backoffice:** plays and top-ups by name and time, system status, alerts everywhere, activity log; session-timeout messages ([#105](https://github.com/itsivali/4draws-lottery-platform/issues/105)) ([f5cc5c6](https://github.com/itsivali/4draws-lottery-platform/commit/f5cc5c628bdf3e6071067e8fc8c555f7e9aa7b77))
* **backoffice:** polish, money switches, rule editing and job controls (ADR 0036), and the 4draws indigo design language ([#138](https://github.com/itsivali/4draws-lottery-platform/issues/138), [#141](https://github.com/itsivali/4draws-lottery-platform/issues/141), [#146](https://github.com/itsivali/4draws-lottery-platform/issues/146)) ([e178a3d](https://github.com/itsivali/4draws-lottery-platform/commit/e178a3d9bdaeff9108ca7e59f8d02f24260ea773))
* **backoffice:** redesign on Tailwind and shadcn/ui ([#47](https://github.com/itsivali/4draws-lottery-platform/issues/47)) ([5dca00c](https://github.com/itsivali/4draws-lottery-platform/commit/5dca00c45a0ec65e40867647b9e030bed863eb60))
* **backoffice:** show staff by name instead of email address ([#65](https://github.com/itsivali/4draws-lottery-platform/issues/65)) ([15b85a2](https://github.com/itsivali/4draws-lottery-platform/commit/15b85a2fd97fab765d92e0196c3261b3e3029a01))
* **backoffice:** staff sign in with Google or Apple; staff, finance and KYC queue ([#45](https://github.com/itsivali/4draws-lottery-platform/issues/45)) ([5bb98f1](https://github.com/itsivali/4draws-lottery-platform/commit/5bb98f15956699d030e26a861f0ac6d977c1856c))
* **backoffice:** the activity log is filtered and exported, and each player has a timeline and a player pack (ADR 0026) ([#116](https://github.com/itsivali/4draws-lottery-platform/issues/116)) ([31f7587](https://github.com/itsivali/4draws-lottery-platform/commit/31f75872988ae265493a13355ec897b02d71c94a))
* **brand:** the Tajirika mark, app icons and favicons; hero surfaces lose their rings ([#79](https://github.com/itsivali/4draws-lottery-platform/issues/79)) ([686fab2](https://github.com/itsivali/4draws-lottery-platform/commit/686fab28aac9c90ecde5f7b80e6fcb6a666dd2a9))
* **compliance:** an operating mode — money moves only when allowed, real money only with a licence and two admins (ADR 0027) ([#121](https://github.com/itsivali/4draws-lottery-platform/issues/121)) ([846a978](https://github.com/itsivali/4draws-lottery-platform/commit/846a9780d4fce0344f879b8b9960a589e469bf3e))
* **compliance:** refund unpayable balances to source; record the client's country, Kenya only when live (ADR 0031) ([#128](https://github.com/itsivali/4draws-lottery-platform/issues/128)) ([01f9be1](https://github.com/itsivali/4draws-lottery-platform/commit/01f9be1a3c6c3f481f25f49eb6e22933e2eda6b3))
* **compliance:** transaction monitoring; rules raise cases, a case can hold a player's money (ADR 0033) ([#131](https://github.com/itsivali/4draws-lottery-platform/issues/131)) ([9fe62eb](https://github.com/itsivali/4draws-lottery-platform/commit/9fe62ebd72cca6d21e5ab1581e42dc7b2d0a900d))
* **db:** phase 1 schema, roles, ledger and wallet invariants, clock ([#12](https://github.com/itsivali/4draws-lottery-platform/issues/12)) ([7dc6ba6](https://github.com/itsivali/4draws-lottery-platform/commit/7dc6ba69797472a0e86d4f29c6d2d53739652501))
* **design:** a bolder brand, a richer sunset, motion and larger type ([#83](https://github.com/itsivali/4draws-lottery-platform/issues/83)) ([37aa4f9](https://github.com/itsivali/4draws-lottery-platform/commit/37aa4f904d6196c60c073131c65f293e7184ecad))
* **design:** a screen-by-screen pass: a welcome by name, eyebrow sections, card icons, a raised navigation bar ([#94](https://github.com/itsivali/4draws-lottery-platform/issues/94)) ([6a44bdb](https://github.com/itsivali/4draws-lottery-platform/commit/6a44bdb3c7aba3e75f53a7c9131efbd237aa9159))
* **design:** cards stand off a warm page with a deeper lift, in the app and the back office ([#92](https://github.com/itsivali/4draws-lottery-platform/issues/92)) ([711f835](https://github.com/itsivali/4draws-lottery-platform/commit/711f835b558bf13f63a51b20400014dbdcda469f))
* **design:** the sign-in pages get a sunset header, a raised card and new words ([#91](https://github.com/itsivali/4draws-lottery-platform/issues/91)) ([10d6cfa](https://github.com/itsivali/4draws-lottery-platform/commit/10d6cfad60d6993f982fcc6016b06040e836600e))
* **draws:** personal draw periods counted from each player's first play ([#44](https://github.com/itsivali/4draws-lottery-platform/issues/44)) ([bc03927](https://github.com/itsivali/4draws-lottery-platform/commit/bc03927cd48a3f8db88ec462d7a0e08b4c98af44))
* **draws:** public results, draw verifier, reconciliation and late-step monitoring (phase 4 slice 3) ([#34](https://github.com/itsivali/4draws-lottery-platform/issues/34)) ([5e0a3fa](https://github.com/itsivali/4draws-lottery-platform/commit/5e0a3faf1f4ee54bb4ec413be29f8c4a2bdb6c6d))
* **draws:** the draw lifecycle from frozen entries to approved, funded results (phase 4 slice 2) ([#33](https://github.com/itsivali/4draws-lottery-platform/issues/33)) ([80a5a3b](https://github.com/itsivali/4draws-lottery-platform/commit/80a5a3b5340da935b13b3dc0fe8385b85419071e))
* **draws:** verified drand beacons; phase 4 plan (slice 1) ([#32](https://github.com/itsivali/4draws-lottery-platform/issues/32)) ([b570a4f](https://github.com/itsivali/4draws-lottery-platform/commit/b570a4f77475bcd3d22508c15a85d7a486a3a14c))
* **draws:** winners of draw prizes are told by email (ADR 0042) ([#163](https://github.com/itsivali/4draws-lottery-platform/issues/163)) ([88f711e](https://github.com/itsivali/4draws-lottery-platform/commit/88f711e1f89445606d5d4a6cbbe224af75501fa3))
* **finance:** a Finance tab by day, week or month, with the sections an audit asks for and two hashed, audited CSV exports ([#113](https://github.com/itsivali/4draws-lottery-platform/issues/113)) ([f56c50f](https://github.com/itsivali/4draws-lottery-platform/commit/f56c50f40394590459f420c3cb956c29219471d8))
* forgotten passwords are reset by email (staff) and by staff (players) ([#84](https://github.com/itsivali/4draws-lottery-platform/issues/84)) ([b235d84](https://github.com/itsivali/4draws-lottery-platform/commit/b235d8459dd4a4f26778c5bffddd979560a55d12))
* **game:** a spin costs KES 1, so a top-up of a shilling is enough to play ([#86](https://github.com/itsivali/4draws-lottery-platform/issues/86)) ([47e65b3](https://github.com/itsivali/4draws-lottery-platform/commit/47e65b30bb1e7182240e1787ac30f420e5ce6597))
* **game:** daily game reconciliation and odds simulation (phase 3 slice 3) ([#31](https://github.com/itsivali/4draws-lottery-platform/issues/31)) ([ac5ed5f](https://github.com/itsivali/4draws-lottery-platform/commit/ac5ed5fe32d58196ab6d5725deb10c8db285f3ee))
* **game:** paid plays with a provably fair spin (phase 3 slice 2) ([#29](https://github.com/itsivali/4draws-lottery-platform/issues/29)) ([64c989d](https://github.com/itsivali/4draws-lottery-platform/commit/64c989d4e2f708de5fc8a7126d57169902318622))
* **game:** provably fair spin engine and independent verifier; close phase 2 ([#28](https://github.com/itsivali/4draws-lottery-platform/issues/28)) ([e8526e6](https://github.com/itsivali/4draws-lottery-platform/commit/e8526e6eefd4a9a16540be920abc9de3352eef95))
* **httpx:** opt-in diagnostic that logs client address headers ([#9](https://github.com/itsivali/4draws-lottery-platform/issues/9)) ([11f354b](https://github.com/itsivali/4draws-lottery-platform/commit/11f354b5e617bce793fc437bf243ec9f501901de))
* identity is verified before the first withdrawal, not before the first top-up or play ([#89](https://github.com/itsivali/4draws-lottery-platform/issues/89)) ([fc5a9dd](https://github.com/itsivali/4draws-lottery-platform/commit/fc5a9dd46baff56ba8540a5eb423c5d6404cb435))
* **identity:** age at sign-up; verified ID before money in when live (S3a, ADR 0029) ([#124](https://github.com/itsivali/4draws-lottery-platform/issues/124)) ([39e79b3](https://github.com/itsivali/4draws-lottery-platform/commit/39e79b3406a09fb6b6dfcd32006f26c528cf63ab))
* **identity:** an unconfirmed email address is only a claim; the back office shows which are confirmed (ADR 0041) ([#159](https://github.com/itsivali/4draws-lottery-platform/issues/159)) ([1e13596](https://github.com/itsivali/4draws-lottery-platform/commit/1e13596447630df56206d566b2c6643053d26cf4))
* **identity:** closing an account erases what the law does not require (ADR 0037) ([#149](https://github.com/itsivali/4draws-lottery-platform/issues/149)) ([15c806d](https://github.com/itsivali/4draws-lottery-platform/commit/15c806dcb45f958b183e49857f3bab6fad84e3be))
* **identity:** eligibility checked again when money moves; status history; self-exclusion signs out (ADR 0030) ([#126](https://github.com/itsivali/4draws-lottery-platform/issues/126)) ([f9faac1](https://github.com/itsivali/4draws-lottery-platform/commit/f9faac14a4d4582edb35d17dee2a5ed9d65f0231))
* **identity:** email addresses are confirmed by an emailed link; emails carry the brand (ADR 0040) ([#158](https://github.com/itsivali/4draws-lottery-platform/issues/158)) ([0a8bc88](https://github.com/itsivali/4draws-lottery-platform/commit/0a8bc8864489c097b07590322a367fe5b7ca029d))
* **identity:** Google sign-in finds the account by its email address (ADR 0039) ([#154](https://github.com/itsivali/4draws-lottery-platform/issues/154)) ([fd681a3](https://github.com/itsivali/4draws-lottery-platform/commit/fd681a39760cf1a19d7f1adb9931fe0ccd3d87e8))
* **identity:** otp sign-in, tokens, sessions, devices and sso linking ([#15](https://github.com/itsivali/4draws-lottery-platform/issues/15)) ([537f8e6](https://github.com/itsivali/4draws-lottery-platform/commit/537f8e6d9424c478ef4429bb88f016188b52bda5))
* **identity:** password accounts with phone ownership proved by m-pesa, no sms ([#23](https://github.com/itsivali/4draws-lottery-platform/issues/23)) ([b8a742d](https://github.com/itsivali/4draws-lottery-platform/commit/b8a742d8f9963c92e19556099347d15e4e024f68))
* **identity:** show the Google account's photo; Google and Apple accounts set a password right after signing in (ADR 0035) ([#134](https://github.com/itsivali/4draws-lottery-platform/issues/134)) ([f5880b3](https://github.com/itsivali/4draws-lottery-platform/commit/f5880b3253735506abd5155f3817e64a1560627b))
* **kyc:** email the reviewers a back-office link when an identity submission waits ([#62](https://github.com/itsivali/4draws-lottery-platform/issues/62)) ([474737b](https://github.com/itsivali/4draws-lottery-platform/commit/474737b528e350010345b4528f9aaee2f0f2fd78))
* **kyc:** manual identity review without a registry provider ([#23](https://github.com/itsivali/4draws-lottery-platform/issues/23)) ([ec9be0f](https://github.com/itsivali/4draws-lottery-platform/commit/ec9be0ff55da5d3637ecb1d460a534f1e38d7dcf))
* **kyc:** national-id verification, responsible-gaming limits and eligibility ([#16](https://github.com/itsivali/4draws-lottery-platform/issues/16)) ([d6baa58](https://github.com/itsivali/4draws-lottery-platform/commit/d6baa5847ef7dbe32c9d43ba2cb2ccd818154caa))
* **mobile:** a signed-in player who forgot their password can be emailed the reset link ([#162](https://github.com/itsivali/4draws-lottery-platform/issues/162)) ([c1be631](https://github.com/itsivali/4draws-lottery-platform/commit/c1be631546e8987b2e04f0ed1df8b7856f20e006))
* **mobile:** Material 3 in the 4draws indigo; native buttons, navigation, transitions; less 3D; wheel centred ([#144](https://github.com/itsivali/4draws-lottery-platform/issues/144)) ([396ffad](https://github.com/itsivali/4draws-lottery-platform/commit/396ffad80d048cd7ea756412b99440b98eb15e33))
* **mobile:** premium player app on design system v2 ([#48](https://github.com/itsivali/4draws-lottery-platform/issues/48)) ([5873658](https://github.com/itsivali/4draws-lottery-platform/commit/587365859a32e66c0487197112864f85261cd437))
* **mobile:** redesign the player app — soft glows, light big numbers, frosted chips, dotted dial (MASTER v3) ([#140](https://github.com/itsivali/4draws-lottery-platform/issues/140)) ([803d05b](https://github.com/itsivali/4draws-lottery-platform/commit/803d05bd65f2f9c506590c0e1b817fe85da0b53f))
* **mobile:** sign-in as one card in the middle of the brand colour; cards that stand out on their shadows; smoother transitions ([#147](https://github.com/itsivali/4draws-lottery-platform/issues/147)) ([9bf9bdd](https://github.com/itsivali/4draws-lottery-platform/commit/9bf9bdd2fd8894401575d552b01a0ec53e3e120e))
* **ops:** kra remittance batches and alerts with a payout freeze ([#39](https://github.com/itsivali/4draws-lottery-platform/issues/39)) ([48b5fc7](https://github.com/itsivali/4draws-lottery-platform/commit/48b5fc72f2d957371c32305f304cdcaa10cd4c44))
* password managers can save back-office and player passwords ([#81](https://github.com/itsivali/4draws-lottery-platform/issues/81)) ([3c1484f](https://github.com/itsivali/4draws-lottery-platform/commit/3c1484fd186766b028cb2f4f9ea2d48f344c5ff1))
* **payments:** buy goods top-ups into a till; shelve the paybill ([#26](https://github.com/itsivali/4draws-lottery-platform/issues/26)) ([a9c92d9](https://github.com/itsivali/4draws-lottery-platform/commit/a9c92d99d407830f8138f5704d340618b4587171))
* **payments:** daraja client and fault-injecting mock (phase 2 slice 1) ([#26](https://github.com/itsivali/4draws-lottery-platform/issues/26)) ([8c575b9](https://github.com/itsivali/4draws-lottery-platform/commit/8c575b993424d1642ceabfc21a0691007de02480))
* **payments:** m-pesa b2c client and mock for payouts (phase 5 slice 1) ([#35](https://github.com/itsivali/4draws-lottery-platform/issues/35)) ([c0b8afd](https://github.com/itsivali/4draws-lottery-platform/commit/c0b8afd96b44fc73d65dd95b30ab1bd4f40018dd))
* **payments:** operator pays the deposit excise; KES 1 testing money ([#43](https://github.com/itsivali/4draws-lottery-platform/issues/43)) ([03b8f5e](https://github.com/itsivali/4draws-lottery-platform/commit/03b8f5eaf79e0bac10e823def41e207b8f2aa399))
* **payments:** paybill (c2b) payments verified with transaction status (phase 2 slice 3) ([#18](https://github.com/itsivali/4draws-lottery-platform/issues/18)) ([4342750](https://github.com/itsivali/4draws-lottery-platform/commit/43427502f2921549536ae605bc25906e5ea63780))
* **payments:** realtime top-up confirmation over server-sent events ([#25](https://github.com/itsivali/4draws-lottery-platform/issues/25)) ([9a35567](https://github.com/itsivali/4draws-lottery-platform/commit/9a355671d8aa299576ec264890c59b5a44639708))
* **payments:** reversals, per-player debt and daily internal reconciliation (phase 2 slice 4) ([#13](https://github.com/itsivali/4draws-lottery-platform/issues/13)) ([e547bfe](https://github.com/itsivali/4draws-lottery-platform/commit/e547bfe49be5812cddb69dbfe47171b3b190288d))
* **payments:** stk top-up end to end (phase 2 slice 2) ([#27](https://github.com/itsivali/4draws-lottery-platform/issues/27)) ([4429324](https://github.com/itsivali/4draws-lottery-platform/commit/442932491667f7ce7a65ee8385d449c7139d6fc5))
* **payments:** the M-Pesa prompt names Tajirika, not TOPUP ([#87](https://github.com/itsivali/4draws-lottery-platform/issues/87)) ([3d9641c](https://github.com/itsivali/4draws-lottery-platform/commit/3d9641cb8a397b0db0403bcdfe9585ee460898dc))
* **payments:** top-ups M-Pesa completed but never credited are reconciled from the receipt (ADR 0024) ([#114](https://github.com/itsivali/4draws-lottery-platform/issues/114)) ([72c0ef1](https://github.com/itsivali/4draws-lottery-platform/commit/72c0ef151a062e64e53976ce2dcbb17d23733fbb))
* **payouts:** a settled payout's receipt is proved by M-Pesa Transaction Status (ADR 0034) ([#130](https://github.com/itsivali/4draws-lottery-platform/issues/130)) ([221c885](https://github.com/itsivali/4draws-lottery-platform/commit/221c885b65325b46779368542ce97c5c60b9a703))
* **payouts:** prize payouts, kra withholding feed and payout reconciliation (phase 5 slice 3) ([#37](https://github.com/itsivali/4draws-lottery-platform/issues/37)) ([1d4ee5c](https://github.com/itsivali/4draws-lottery-platform/commit/1d4ee5c8738275575e98cae954b0d22e021be2e7))
* **payouts:** prizes repay winners' debt; certificates name no winners ([#38](https://github.com/itsivali/4draws-lottery-platform/issues/38)) ([27f107e](https://github.com/itsivali/4draws-lottery-platform/commit/27f107e62741c3d8a8cbab0dd55d19039e922b8e))
* **payouts:** two people release and settle payouts; lotteryctl operators sign in; staff record a player's self-exclusion (ADR 0032) ([#129](https://github.com/itsivali/4draws-lottery-platform/issues/129)) ([5c2f7dd](https://github.com/itsivali/4draws-lottery-platform/commit/5c2f7dda6a777a001e9e28fb5fed83bee4e787ec))
* **payouts:** withdrawals through m-pesa b2c, confirmed before final (phase 5 slice 2) ([#36](https://github.com/itsivali/4draws-lottery-platform/issues/36)) ([71113c6](https://github.com/itsivali/4draws-lottery-platform/commit/71113c6f6a58bd15ff7d18409469000e7b7e531b))
* phase 6 — flutter player app, back-office api and back office ([#41](https://github.com/itsivali/4draws-lottery-platform/issues/41)) ([316b1af](https://github.com/itsivali/4draws-lottery-platform/commit/316b1af686f1d1734171e8457dddfee4329bf568))
* phases 7–8 — device attestation and production hardening ([#42](https://github.com/itsivali/4draws-lottery-platform/issues/42)) ([f8a359a](https://github.com/itsivali/4draws-lottery-platform/commit/f8a359a62c262ed4b050833bde247d3c69f63354))
* **platform:** idempotency middleware, valkey rate limiter and audit writer ([#14](https://github.com/itsivali/4draws-lottery-platform/issues/14)) ([7f87396](https://github.com/itsivali/4draws-lottery-platform/commit/7f87396c1d3403cf93b80861f366b31cea93797f))
* **platform:** opentelemetry wiring, erd generator and phase 1 checkpoint ([#18](https://github.com/itsivali/4draws-lottery-platform/issues/18)) ([a916536](https://github.com/itsivali/4draws-lottery-platform/commit/a91653645658230ba888a416e4e95d344ca39db8))
* players give an email address at sign-up and reset a forgotten password themselves (ADR 0021) ([#88](https://github.com/itsivali/4draws-lottery-platform/issues/88)) ([57e87b5](https://github.com/itsivali/4draws-lottery-platform/commit/57e87b50c662e7f711e2bc8f1609d4a9fdf5bdc3))
* players give their first and second names; the account screen shows them above the number ([#93](https://github.com/itsivali/4draws-lottery-platform/issues/93)) ([d13766e](https://github.com/itsivali/4draws-lottery-platform/commit/d13766ebb505a527608c9627300f8dcd4e05d6b1))
* players sign in with Google or Apple; a new identity gives its phone number ([#85](https://github.com/itsivali/4draws-lottery-platform/issues/85)) ([dec6c95](https://github.com/itsivali/4draws-lottery-platform/commit/dec6c95bb1a910e6fec3dac0b8e2156346922dba))
* rename the product from Bahati to Tajirika ([#64](https://github.com/itsivali/4draws-lottery-platform/issues/64)) ([9316413](https://github.com/itsivali/4draws-lottery-platform/commit/9316413be09a3457719ff3146dad2c92622557e2))
* sign-up asks for first name, second name and ID number; browsers can generate the password ([#108](https://github.com/itsivali/4draws-lottery-platform/issues/108)) ([df13413](https://github.com/itsivali/4draws-lottery-platform/commit/df13413e05fb001d312a7a544f3c6cab06825b34))
* the player's name is the one on their identity submission; nothing is asked at sign-up ([#96](https://github.com/itsivali/4draws-lottery-platform/issues/96)) ([b3129cf](https://github.com/itsivali/4draws-lottery-platform/commit/b3129cf62a73a1cc4227598ac6b34ef0f35d8e9a))
* the product is 4draws: name, logo, icons, app ids and the M-Pesa prompt (the domain follows in its own change) ([#143](https://github.com/itsivali/4draws-lottery-platform/issues/143)) ([e6e9a3a](https://github.com/itsivali/4draws-lottery-platform/commit/e6e9a3a32271a907b73bd4c72b422ff8a52753c8))
* the review email names the player; a way back in for a locked-out admin ([#78](https://github.com/itsivali/4draws-lottery-platform/issues/78)) ([6b9b16b](https://github.com/itsivali/4draws-lottery-platform/commit/6b9b16b1fbd09bf51bb91973686da9793e6ae357))
* the sites move to 4draws.co.ke ([#145](https://github.com/itsivali/4draws-lottery-platform/issues/145)) ([52f333f](https://github.com/itsivali/4draws-lottery-platform/commit/52f333ffb57035843a9a517b9bdcc41e0c955d83))
* **wallet:** ledger posting rules, journal store and wallet core ([#13](https://github.com/itsivali/4draws-lottery-platform/issues/13)) ([c33ecea](https://github.com/itsivali/4draws-lottery-platform/commit/c33eceace09eb1a9a963dc2b3eb46415b798dfa2))
* **web,mobile:** privacy, terms, responsible gambling and account deletion pages; in-app links; demo banner (S8) ([#137](https://github.com/itsivali/4draws-lottery-platform/issues/137)) ([82efc99](https://github.com/itsivali/4draws-lottery-platform/commit/82efc9925d130652ad47abe4764275d067331563))
* **web:** a favicon Google can show beside the result; "Create account" at its own address ([#111](https://github.com/itsivali/4draws-lottery-platform/issues/111)) ([714e558](https://github.com/itsivali/4draws-lottery-platform/commit/714e558255d114d09c0b92ea17a637dc2906e89e))
* **web:** search and share: a crawlable landing, full head tags, structured data, share image, sitemap, path URLs ([#97](https://github.com/itsivali/4draws-lottery-platform/issues/97)) ([7b35a01](https://github.com/itsivali/4draws-lottery-platform/commit/7b35a01ed0d468e5634fa5cf10db084938a91cf8))
* **web:** the browser tab shows the app's logo ([#156](https://github.com/itsivali/4draws-lottery-platform/issues/156)) ([327e888](https://github.com/itsivali/4draws-lottery-platform/commit/327e888f78206fe30feb6f27a7c33539c78b1ea7))
* **web:** the root address is the landing; the app starts on its own paths ([#100](https://github.com/itsivali/4draws-lottery-platform/issues/100)) ([67577cf](https://github.com/itsivali/4draws-lottery-platform/commit/67577cf2be7411f15798999819b172185eff2b8a))


### Bug Fixes

* **backoffice:** harden the api client, loads, the review queue, the session and forms ([#49](https://github.com/itsivali/4draws-lottery-platform/issues/49)) ([55b7d84](https://github.com/itsivali/4draws-lottery-platform/commit/55b7d845cd0e81eebcdb046b435ba937b00a229d))
* **backoffice:** shorter sign-in text; no line under the card ([#157](https://github.com/itsivali/4draws-lottery-platform/issues/157)) ([6b97d36](https://github.com/itsivali/4draws-lottery-platform/commit/6b97d363351b4c87ff864d94a32b05e2d0d9adfc))
* **ci:** make the CI run green again ([#4](https://github.com/itsivali/4draws-lottery-platform/issues/4)) ([b749db1](https://github.com/itsivali/4draws-lottery-platform/commit/b749db1f7cb5e1912469364ee10b35e5e8324c04))
* **ci:** the security job may read pull requests on the private repository ([#99](https://github.com/itsivali/4draws-lottery-platform/issues/99)) ([2fadc20](https://github.com/itsivali/4draws-lottery-platform/commit/2fadc20ae13b3f435a2f694079b050aab08422be))
* **config:** a generated callback token alone does not turn payments on ([#29](https://github.com/itsivali/4draws-lottery-platform/issues/29)) ([7e30a5c](https://github.com/itsivali/4draws-lottery-platform/commit/7e30a5c93daddf8ba6940d9baa61d4f148109ca9))
* **db:** apply a migration numbered below one already live ([#90](https://github.com/itsivali/4draws-lottery-platform/issues/90)) ([36611aa](https://github.com/itsivali/4draws-lottery-platform/commit/36611aa7cdcd7292ebef84efc36d49f81db26948))
* **deploy:** read the client address from CF-Connecting-IP on Render ([#10](https://github.com/itsivali/4draws-lottery-platform/issues/10)) ([225fc8b](https://github.com/itsivali/4draws-lottery-platform/commit/225fc8b8c32dc41ad33a3aee6c08b5740087c5e2))
* make Dockerfile build the api by default and add Render blueprint ([#11](https://github.com/itsivali/4draws-lottery-platform/issues/11)) ([4225257](https://github.com/itsivali/4draws-lottery-platform/commit/4225257375732c7963902aa419d42dfb5b0988e0))
* **mobile:** /login and other guessed addresses go to sign-in; signing in never returns to a page that does not exist ([#142](https://github.com/itsivali/4draws-lottery-platform/issues/142)) ([8c5edaa](https://github.com/itsivali/4draws-lottery-platform/commit/8c5edaaad98a41e9942fc648ee063837f821827e))
* **mobile:** harden plays, money requests, sessions and the api client ([#50](https://github.com/itsivali/4draws-lottery-platform/issues/50)) ([1f65fe4](https://github.com/itsivali/4draws-lottery-platform/commit/1f65fe4ebfdc688098966cf10615b5e8288fc484))
* **mobile:** sign out in the brand's indigo, not red; Google's own button fits its column and is a pill ([#152](https://github.com/itsivali/4draws-lottery-platform/issues/152)) ([b63c53c](https://github.com/itsivali/4draws-lottery-platform/commit/b63c53cd05548b60bc710ffbe2579ffb2a512c0c))
* **payments:** accept the sandbox's zero-padded success code; use shortcode 600992 ([#19](https://github.com/itsivali/4draws-lottery-platform/issues/19)) ([3c5a6d2](https://github.com/itsivali/4draws-lottery-platform/commit/3c5a6d28283919da919737319a4e0892f55da624))
* **payments:** audit a receipt claim M-Pesa refuses to look up ([#6](https://github.com/itsivali/4draws-lottery-platform/issues/6)) ([e0fb4d5](https://github.com/itsivali/4draws-lottery-platform/commit/e0fb4d5c623d0a63a581fdf770dad9585573b8e5))
* **payments:** back off when Daraja throttles the status query; log callbacks; say what a waiting top-up is waiting for ([#101](https://github.com/itsivali/4draws-lottery-platform/issues/101)) ([88396cd](https://github.com/itsivali/4draws-lottery-platform/commit/88396cdf267b96e50c1b82b5949c23f46d8790fc))
* **payments:** M-Pesa callbacks are claims — first kept, must match the prompt, late ones confirmed by M-Pesa (ADR 0028) ([#123](https://github.com/itsivali/4draws-lottery-platform/issues/123)) ([c6aae60](https://github.com/itsivali/4draws-lottery-platform/commit/c6aae600fd3b24ad2ed9a2007538f5c415cdd31a))
* **payments:** pace STK status queries so Daraja does not throttle them ([#30](https://github.com/itsivali/4draws-lottery-platform/issues/30)) ([f7b4f80](https://github.com/itsivali/4draws-lottery-platform/commit/f7b4f806a53265ebd2a5ecb7e047ae5b4f7941c0))
* **payments:** sandbox top-ups always settle; one verify job per payment; retry throttled pushes ([#102](https://github.com/itsivali/4draws-lottery-platform/issues/102)) ([259b1d2](https://github.com/itsivali/4draws-lottery-platform/commit/259b1d26eb62d103122f563ab1ab8b79d2629a70))
* **payments:** sandbox top-ups prove the account's number, for new and existing accounts ([#103](https://github.com/itsivali/4draws-lottery-platform/issues/103)) ([8302eb1](https://github.com/itsivali/4draws-lottery-platform/commit/8302eb14c5812d4fcbf0197d4229a41317b42873))
* **payments:** the M-Pesa prompt says Tajirika again ([#109](https://github.com/itsivali/4draws-lottery-platform/issues/109)) ([2547a68](https://github.com/itsivali/4draws-lottery-platform/commit/2547a68f478ababb8b0b9abaecc80275ac82be4b))
* **payments:** the sandbox credits only real M-Pesa payments ([#106](https://github.com/itsivali/4draws-lottery-platform/issues/106)) ([3252590](https://github.com/itsivali/4draws-lottery-platform/commit/325259013d8a95e84122151a9eff1e1bdf07f8bc))
* **payments:** tie top-ups to the paybill and say why Daraja refuses a request ([#27](https://github.com/itsivali/4draws-lottery-platform/issues/27)) ([35c5984](https://github.com/itsivali/4draws-lottery-platform/commit/35c59840629c472ed4c303250b126f7236178854))
* **top-ups:** a top-up M-Pesa never confirmed is shown as "not confirmed yet", not left "waiting" ([#110](https://github.com/itsivali/4draws-lottery-platform/issues/110)) ([8d62fe8](https://github.com/itsivali/4draws-lottery-platform/commit/8d62fe8dfa33138068d1d4c777c58c5519c68332))
* **web:** the player app and the back office show the same tab icon ([#155](https://github.com/itsivali/4draws-lottery-platform/issues/155)) ([b654fcb](https://github.com/itsivali/4draws-lottery-platform/commit/b654fcb30a59c13020c95438ffa9845600f8dc41))
* **web:** the sign-in form fits a laptop window without scrolling; a tab icon that reads at 16 px; no scroll bar on the signed-out page ([#151](https://github.com/itsivali/4draws-lottery-platform/issues/151)) ([dd3d6d2](https://github.com/itsivali/4draws-lottery-platform/commit/dd3d6d24d01780320f777cc3b3fcb9050954be6b))
* **web:** typing and pasting work again after the window loses focus ([#63](https://github.com/itsivali/4draws-lottery-platform/issues/63)) ([5f73e68](https://github.com/itsivali/4draws-lottery-platform/commit/5f73e685278e75ca7f51b64012fa237eb793c2a6))
