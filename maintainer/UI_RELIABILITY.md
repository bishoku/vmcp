# UI reliability and interaction coverage

Tracking [#267](https://github.com/bishoku/vmcp/issues/267) · Phase 0 baseline at `b49c6ff` (includes #266).

## What counts as evidence

Start from a visible control, activate it like a user and assert an observable result.
For edits, distinguish changing the draft, dispatching the intended request once and
reading back the saved value. For Cancel, read-only roles and blocked operations, check
that no unintended writes occur. A successful mocked PATCH only proves the client contract.
Keep a regression test that fails on the broken version of each UI fix.

Reproduce from the repo root after the checkout's `npm ci --prefix web`.

```sh
npm test --prefix web
npm run test:browser --prefix web -- --list
npm run test:browser --prefix web -- --config playwright.live.config.ts --list
npm run format --prefix web
npm run test:browser --prefix web
```

| Suite | Baseline | What it exercises |
| --- | ---: | --- |
| Vitest | 447 tests in 68 files | jsdom components and logic. Count executed cases, including generated cases. |
| Playwright | 273 tests in 58 files | Chromium with API fixtures. Includes viewport variants. |
| Live Playwright | 4 tests in 3 files | Separate disposable stack. See [live prerequisites](Development.md). Listing does not run it. |

The PR web job runs Vitest and the standard browser suite. Its browser step has a
10-minute timeout. Run new checks in a focused suite first and measure CI duration before
expanding the matrix. Keep existing checks required.

## Native file selection · P0

A picker pass requires a real click and a Playwright `filechooser` event followed by
a visible result. At baseline only **1 of 7** controls meets that standard.
Direct file assignment exercises processing only. A gap means unverified behavior.

| Control | Source under web/src | Baseline evidence | Next assertion |
| --- | --- | --- | --- |
| Import operations file | connections/RESTDefinitionTransfer.tsx | rest-import opens picker and reviews a match at 1280 and 390 px | Cancel, reopen and select the same file without an implicit write |
| Definition file | connections/RESTImportDialog.tsx | rest-import assigns a file directly and checks text before Analyze | Click picker, reject a vMCP file, retry YAML |
| CLI package | pages/Plugins.tsx | composite-management assigns a file directly and publishes | Click picker, reject empty input and retry a valid package |
| Certificate file | pages/Certificates.tsx | certificate-expiry covers the login notice | Choose a PEM and check validation before upload |
| Upload CA PEM | pages/UpstreamDetailForm.tsx | No picker assertion | Populate CA only, cancel and reopen |
| Upload client certificate | pages/UpstreamDetailForm.tsx | No picker assertion | Populate client certificate only and respect field permissions |
| Import configuration | pages/GitOps.tsx | settings-design checks preview state | Load JSON, invalidate previous preview and require explicit Apply |

Use synthetic files. Check cancellation, same-file reselection, malformed and oversized
input where limited, denied roles and no premature writes. Test the OS dialog's cancellation
manually where automation only clears the input.

## Critical action inventory

Entries name representative files under [browser](../web/browser/) without `.spec.ts`.
C denotes a component or logic test under [src](../web/src/), L a separate live spec.
Every row pairs current evidence with the next test to add or verify. Group related
routes from [App.tsx](../web/src/App.tsx) by workflow. This is a prioritised sample,
not a count of all buttons or a percentage of actions covered.

| Area and action | Current evidence | Next observable outcome | Priority |
| --- | --- | --- | --- |
| REST import, edit and save | rest-import, C RESTUpstreamEditor, L rest-schema-checks (draft only) | Apply selected operations, save once and read back the chosen definitions | P0 |
| REST export | C RESTUpstreamEditor covers import of encoded data | Click Export operations, parse downloaded JSON, check redaction and re-import | P0 |
| REST row menu and schema dialogs | rest-operation-details, rest-schema-workspace | Duplicate the intended row with keyboard, cancel removal, restore focus | P0 |
| MCP upstream create, cancel and edit | server-editors-design, detail-pages, C UpstreamEdit, L connection | Failed Save retains headers and retry updates the intended version once | P0 |
| Mock creation and rules | mock-upstream, C MockRulesEditor | Dismiss nested rule editor without losing the parent draft | P0 |
| Virtual server edit and publish | server-editors-design, buttons-design (busy and failed save), configuration-permissions, C VirtualServerDetail, L connection | Double submit, reload and verify exactly one publication change | P0 |
| Plugin upload and composite binding | composite-management, C CompositeManagement | Denied publication leaves saved binding intact and retryable | P0 |
| Certificates and upstream TLS | certificate-expiry, invocation-security-design (authentication) | Check all three PEM flows above and isolation of draft values | P0 |
| Configuration preview and apply | settings-design, C GitOps | Stale preview cannot apply after file replacement | P0 |
| Sign-in, recovery and logout | sign-in-design, navigation-design | Dismiss a mobile menu during session expiry without replaying a write | P0 |
| Roles, mappings and access | authorization, configuration-permissions, C Authorization | Revocation while a confirmation is open blocks the write | P0 |
| Agent keys, identities and admin tokens | identity-management, dialogs, settings-design, C AgentKeys and Identities | Rotation submits once and never exposes the secret after acknowledgement | P0 |
| Ownership and tool grants | ownership, bulk-access | Retry only failed items after a partial bulk conflict | P0 |
| Change requests and approvals | change-requests, detail-pages | Reopen reviewed request and verify final status | P0 |
| Invocation policy | invocation-security-design, C InvocationSecurity, L invocation-security | Failed save keeps selections and prevents misleading success | P0 |
| Connections and setup | connections, setup-design, C Connections, L connection | Cancel verification and ignore late success from a previous target | P1 |
| Settings and API downloads | settings-design, C Settings | Parse downloaded OpenAPI and check selected format and name | P1 |
| Audit filters, copy and access | audit-design, audit-permissions, C Audit | Clipboard denial reports failure without leaking hidden payload | P1 |
| Change history | navigation-design, C History | Follow scoped detail, go back and retain pagination in browser | P1 |
| Omni discovery and preview | omni, omni-audit | Slow stale search cannot replace the latest result | P1 |

## Cross-cutting follow-up

- Start runtime monitoring in the REST tests. At baseline only access-volume listens for
  `pageerror`. Include the action step and a sanitized failure category in diagnostics.
- Use selection-design as the touch example. A 390 px viewport alone still uses mouse
  input. Repeat high-risk menu and modal actions with touch and keyboard.
- Use keyboard-design and dialogs for focus checks, audit-design for clipboard values,
  settings-design for downloads and configuration-permissions for forbidden requests.
- 49 standard spec files call `screenshot`, none use `toHaveScreenshot`. Stabilize data,
  fonts and animations before comparing selected critical states.
- Recheck this inventory when routes, file controls or actions change. For each closed
  gap record the spec, activation method, outcome and whether persistence was exercised.

## Baseline execution

All 447 Vitest and 273 standard Playwright cases passed locally. The live suite was
listed only. The preview server logged a refused proxy connection to `/api/v1/me`
during the green run. Isolate the originating test before enabling strict monitoring
suite-wide. The contrast test in polish opens the app without API fixtures.

## Phase 1 · Standard browser suite

Import `test` from [guarded-test](../web/browser/guarded-test.ts) in every standard
browser spec. The live Docker suite runs separately. The guard watches the test page for uncaught
exceptions, console errors, network failures, HTTP errors and unexpected API writes.
It reports categories without copying URLs or console contents into assertion messages.
Playwright traces still need to be treated as sensitive.

- Register `guard.expectRequest('PATCH', path)` before the user action or declare the
  expected sequence at the start of the scenario.
  Each call accounts for one request in order. Keep payload and visible result checks.
  The query-only POST exceptions are listed in the fixture.
- Register `guard.expectHttpError(path, status)` before an intentional error.
  It requires one matching response and allows its Chromium resource error once.
  Register login failures before navigation, including in shared setup hooks.
- Use `guard.allowAbort(path)` only where the scenario cancels a request, for example
  during reload. It covers Chromium ERR_ABORTED on that path for the current test.
  Other transport failures still fail. The request sequence covers /api/v1/ and
  /auth/logout. MCP transport tests assert protocol methods separately.
- [Guard regression tests](../web/browser/guarded-test.spec.ts) deliberately trigger
  errors on an isolated page and check categories without reporting raw payloads.
- Wait for the resulting UI state. Events after test teardown cannot be observed.

Waiting for the session request in the contrast test reproduced HTTP 502 responses
from the preview proxy. The test now supplies its own signed-out session and auth
configuration and waits for the sign-in control. Both pilot specs passed (10 cases).

## Phase 2 · File selection, downloads and clipboard

The standard browser suite now drives all **7 of 7** pickers through a visible trigger.
Use [file-actions](../web/browser/file-actions.ts) to arm the event listener before
clicking. Never assign a file directly to verify that a picker opens.

| Browser spec | User action and observed outcome |
| --- | --- |
| [rest-import](../web/browser/rest-import.spec.ts) | Export JSON with a synthetic private operation header in the source. Compare the entire parsed document with the public definition and import it again. Clear the selection, reject an invalid document, review the same update twice and dismiss it. Try a vMCP file in the OpenAPI picker and recover with YAML. Both 1280 and 390 px runs check draft isolation. |
| [composite-management](../web/browser/composite-management.spec.ts) | Choose an empty CLI package, see the validation error, then choose a non-empty package and complete the mocked upload. |
| [detail-pages](../web/browser/detail-pages.spec.ts) and [configuration-permissions](../web/browser/configuration-permissions.spec.ts) | Load independent CA and client certificate values. Repeat the CA selection after a manual change. Cancel and reopen the editor. Both fields are disabled for metadata-only access. |
| [settings-design](../web/browser/settings-design.spec.ts) | Reject an oversized certificate locally and preview a synthetic certificate without registering it. Reject malformed configuration JSON before Apply. Decline a file replacement and keep the current preview, then accept the same file and require a new preview. Check viewer restrictions, clipboard denial and retry, exact exported clipboard text, and OpenAPI JSON name and content. |

The replacement regression left a rejected filename visible next to the old document.
The configuration importer now clears the file input after capturing the File object.
The draft and its confirmation dialog determine which document is active.

The tests use synthetic data and mocked responses. Clearing a selection through
Playwright does not press the native OS Cancel button. For a manual check, cancel the
platform picker with an existing draft, verify that the draft and preview remain
unchanged, then reopen the picker and select the original file. Backend certificate
validation and system clipboard permission dialogs are outside this browser suite.

## Phase 3 · Menus, dialogs and focus

In the 120-operation REST editor, opening a dialog moved the main scroll offset
from 806 to 804 pixels. The original row stayed mounted. Opening the dialog
marked the parent draft dirty and changed the warning and tab indicators.
The editor now blocks saving during a dialog without changing the parent draft
status. The child protects its own edits until Apply. Typing no longer toggles
the parent's save guard on every keystroke.

The shared dialog keeps the animated dimmer and removes the abrupt full-page
blur. Focus returns without scrolling. The REST actions menu uses the browser
popover layer when available and fixed positioning as a fallback. The menu
opens above the trigger when needed and closes when the trigger leaves view.

- In `rest-operation-details.spec.ts`, check the same DOM node, both scroll
  offsets, row position, draft status, navigation, upstream requests and writes
  across edit, nested discard, Escape and focus restoration.
- Check the final row's Remove action for full visibility. Exercise Tab,
  Shift+Tab, Enter, outside taps and cancellation at a narrow touch viewport.
- In `motion-design.spec.ts`, check the shared backdrop and sample dialog
  opacity during dismissal to catch a flash before unmount.

These checks use Chromium with mocked API data. They detect visible movement,
remounts of the tracked row and unexpected network activity. They do not count
all React renders or measure GPU performance on physical devices.

## Phase 4 · Forms and saved state

| Flow | Regression checks |
| --- | --- |
| [MCP upstream](../web/browser/server-editors-design.spec.ts) | Add and remove a draft header, verify the create payload omits it, and check that undoing the last edit disables Save. Clear a pending value, navigate to an invalid URL from another section, decline discard, accept discard and reopen a clean draft. |
| [Upstream validation](../web/browser/form-validation-design.spec.ts) | Remove two stored headers, re-add one with different capitalization, reject the first PATCH with 422 and correct the URL. Both requests must use the saved version, omit untouched secrets and send null only for the remaining deletion. |
| [REST import](../web/browser/rest-import.spec.ts) | At 390 and 1280 pixels, save the selected and renamed operation once, reload, sign in again and verify the original and imported operations in a clean editor. |
| [Virtual server publication](../web/browser/server-editors-design.spec.ts) | Revert the switch, reapply, change sections, double-click Save and press Enter while the reply is held. Check the version and exact single-field PATCH, reload and reopen the saved switch. |

A removed draft header previously remained in the create payload. Removing a
stored header and adding it again left the deletion pending. The editor now
drops discarded draft values, reuses the saved header spelling and clears
resolved pending-header errors. Test fixtures use synthetic values only.

The standard reload checks read back the mock server's updated state after a
new document load. The [live REST test](../web/browser/live/rest-schema-checks.spec.ts)
also reads the saved upstream from the real API in a disposable Docker stack.
It verifies that only the retained header name and the corrected operation
parameter default are stored.

## Phase 5 · Failure recovery

| Scenario | Observable behavior and evidence |
| --- | --- |
| Delayed reads | [Source tests](../web/src/requests.test.tsx) keep completed panels and reject late updates from an obsolete load, including a source that ignores cancellation. [Browser feedback](../web/browser/feedback-design.spec.ts) advances the clock through a stalled read and retries in place. |
| Lost connection or timeout | A reset or timed-out upstream PATCH leaves the draft editable, releases Save and Cancel, and warns that the outcome is uncertain. No automatic write follows. |
| Incomplete response | A truncated HTTP 200 JSON body cannot confirm a server edit. [API tests](../web/src/api.test.ts) check the saved event and a session change while the body is pending. |
| 409 and 500 | [Browser feedback](../web/browser/feedback-design.spec.ts) checks the visible error and both versioned payloads before and after explicit retry. |
| 422 | [Form validation](../web/browser/form-validation-design.spec.ts) keeps header edits and focuses the rejected URL before correction. |
| 401 and 403 | [Session expiry](../web/browser/interaction.spec.ts) and [permission changes](../web/browser/configuration-permissions.spec.ts) clear unauthorized state without replaying a write. |

The one-minute deadline covers a load through `useSources` and each upstream or
virtual server detail PATCH, including its permission check. Review time is
outside the request deadline. Cancelling a client request cannot establish
whether the server committed it. Check the saved version before retrying.
The transport guard matches each simulated network failure once by method,
path and browser error code. An absent or unexpected failure fails the test.
