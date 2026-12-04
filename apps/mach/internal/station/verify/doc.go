// Package verify is the verify station: it turns "it works" into evidence someone else can inspect, and gives the
// verdict. The verifier (a model in a fresh context) drives the built ticket from outside; this package decides
// everything that can be decided without it: whether verification may start, what must be proven and how, running the
// app and each check's driver, whether each record has real, fresh evidence behind it, and the verdict.
//
//	mach verify start <ticket>          the gates, the suite (or the build's run of it), the contracts, what to prove
//	mach verify capture <ticket> <ID>... | all     MACH starts the app, runs each check's driver, always stops the app
//	mach verify capture <ticket> <driver.py> --out FILE [--input FILE] [-- ARG...]
//	mach verify record <ticket> <ID> --result pass|fail --note TEXT [--evidence FILE]   or   --from FILE
//	mach verify save-run <ticket> --start CMD --ready URL|PORT|LINE [...]   keep a way to run the app as verify.run
//	mach verify kit <ticket> [--add FILE --as NAME | --rename NAME --as NAME]
//	mach verify cannot-drive <ticket> --why TEXT --tried TEXT --tried TEXT
//	mach verify compare <ticket> MOCK-N --result matches|differs|cannot-compare --note TEXT [...]
//	mach verify finish <ticket>         PASS, FAIL_WITH_EVIDENCE, NEEDS_PERSON (or refused: INCOMPLETE_EVIDENCE)
//	mach verify again <ticket> --by NAME           a person sets the last verdict aside
//	mach verify after-release <ticket> --check ID --by NAME --reason TEXT
//	mach verify status <ticket>
//	mach verify browser-check <ticket>
//
// This package is the one writer of verify-start.json and verify-records.json in a ticket's folder and of everything
// under its evidence/ folder that MACH writes: results.json, summary.json, findings.md, test-suite.log,
// contract-check.log, tests-run.log, app-run.log, each check's run.log, app.log and tests.log, the copies of the
// design mocks, and the earlier runs moved to previous-<n>/. It also keeps the project's verify kit
// (.factory/verify-kit/) and the verify.run setting it saves. cell.json is changed only through work.Ticket.Update: its
// stage, and the fields this station owns there ("verification", "proven_after_release").
//
// Drivers stay Python files the verifier writes (evidence/checks/<ID>/driver.py), run with python3 from the ticket's
// checkout. The helper module they import (mach_verify) is carried inside this program and written, when a driver
// runs, into .factory/cache/mach-verify/.
//
// What this station reads of the Factory's current-behaviour view (the shipped specs, for the neighbouring scenarios)
// is a function value in Needs; what it asks of the machine (which programs are installed, starting a browser for a
// moment) is in Needs.System, so a test never starts a real browser.
package verify
