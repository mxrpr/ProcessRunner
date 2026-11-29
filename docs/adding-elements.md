# How to add new elements to the UI

[Back to README](../README.md)

If the behaviour you need can be built from existing elements, you don't need code: draw it as a process and use it from
other processes with **call_process**. Its inputs and outputs work like parameters and return values.

A genuinely new element (a new protocol, an API, an operation) needs code on both sides. The simplest way is a
`bpmn:ServiceTask` with its own `runner:kind`, the same way `ai_prompt` (`kind="ai"`) is built, so no free BPMN element
type is needed. The example below shows it for kind `http`, the way `http_request` was added.

**Backend** (`backend/`):

1. `bpmn.go`: `parseBPMN` turns `serviceTask` into a type by its `runner:kind`. Map the new kind to a type name, for example
   `kind="http"` → `http_request`. In `checkNode`, add a `case` for save checks: required settings, number limits
   with `checkInt`, and `wantOut(n, 1)` for exactly one outgoing flow.
2. `io.go`: add the element's parameters to `ioSpecs`: input names (`in`), output names (`out`), and the
   flags `extraIn`/`extraOut` (user-named parameters) and `kv` (`key=value` outputs). The editor's badges and
   data-flow lines (`app/editor/data-flow.ts`) read the same mapping, so a new element shows up there without code. Validation, conversion and
   the input/output mapping then work automatically.
3. `engine.go`: in the step switch of `execNode`, add a `case` that calls your step function. It receives the
   resolved inputs (`in`) and returns `results`, a map from output name to value, and an error. `mapOutputs` writes the
   mapped ones to data, and the run log, process log, secret scrubbing and step limit apply automatically.
4. `<element>.go` and `<element>_test.go`: the behaviour and its tests (see `ai.go`/`ai_test.go` and
   `receive.go`). Respect `ctx` for cancellation and timeouts, cap the sizes of what you read, and take
   credentials only from secrets through `r.secret(name, host)` so that the host binding applies.

**Frontend** (`frontend/src/`):

5. `app/editor/runner-types.ts`: add one entry to `RUNNER_TYPES` with `type`, `bpmnType` (`bpmn:ServiceTask`),
   `kind`, `icon` (a `bpmn-icon-*` class from bpmn-font, or a `runner-icon-*` class in `styles.css`; it should match
   the canvas icon in `app/editor/runner-renderer.ts`), `title`, `fields` (non-data settings), `inputs`, `outputs`
   and the flags. They must be the same as `ioSpecs`, and nothing but two tests checks it: after step 2, run
   `cd backend && go test -run TestIoSpecsGolden -update .` to write `app/editor/io-specs.json` (the plain
   `go test` fails while the file is older than `ioSpecs`), then edit `RUNNER_TYPES` until `runner-types.spec.ts` passes
   (`cd frontend && npx ng test --watch=false`). The palette, the context pad and the Inputs/Outputs cards
   are built from this list. Put the type in a colour category in `STYLE_OF` in `app/editor/element-style.ts`
   (the build fails until you do); it colours the shape on the canvas, its palette icon and the legend.
6. `assets/runner-moddle.json`: declare any new `runner:*` setting attribute, unless its name clashes with a
   built-in BPMN property (as `script`, `from` and `body` do). Leave clashing names undeclared; they still round-trip.
7. `app/editor/editor.ts`: give the new settings a label, and a special input such as a select or textarea if they need one.

**Then:**

8. Add a row to the tables in the [README](../README.md), and an example process to `scripts/seed.py`.
9. Run `./run_tests.sh` and restart the server. Reload the browser, because an open old UI does not know the new element.

Three kinds of element do not fit the recipe above:

- **Branching elements** (`if`, `else`, `switch`) have no `runner:io`. Their settings are on the outgoing
  `bpmn:SequenceFlow`s (`switch`: `runner:condition`, `runner:order`, and the gateway's standard `default`
  attribute, which bpmn-js draws as a slash). `parseBPMN` collects them while it reads the flows and `checkNode`
  puts `Node.Out` in the order the engine follows, so `execNode` only returns the id of the next node. In the
  editor, a selected flow has no entry in `RUNNER_TYPES`; its panel is built from the gateway (`switch-flow.ts`).
- **Elements that run another process** (`call_process`, `for_each`) run in `walk`, not in `execNode`, because the
  nested steps go into the same run log. Reuse `callee`, `nested`, `calleeOutputs` and `copyBack` in `engine.go`,
  and list the type in `Graph.Calls`, so the save check (the callee exists) and `reachesScript` (the admin rule)
  follow it.

- **Start events** (timer start, webhook start) are not steps with a `kind`: they are a `bpmn:StartEvent` that a
  child event definition turns into a type, and the trigger is outside the engine. To add one:
  1. `bpmn.go`: in `parseBPMN`, the start event is type `start`; a `bpmn:timerEventDefinition` sets `g.Timer` (the
     schedule is checked here), a `bpmn:messageEventDefinition` makes the type `webhook_start`. A new definition goes
     next to them, and the combination rules too (a start event has one definition, and a process one start event).
  2. `io.go`: the start's outputs are the request or firing values (`ioSpecs["webhook_start"]`, with the prefixes
     `json:`, `header:`, `query:`). `engine.go` (`case "webhook_start"` in `execNode`) writes them from the `start`
     map of `executeStart`; run by hand or through `call_process`, nothing is written.
  3. The trigger: `scheduler.go` (timers: it reads each process again after a save) or `webhook.go` (`scheduler.startHook`). Both
     check the process setting (`timerEnabled`, `webhookEnabled`), take the user who last saved the process
     (`savedBy`), ask `canRun` (see the security rules below) for their **current** role, and start the run in the background with
     `startedBy` = `scheduler:<user>` or `webhook:<user>`. A new trigger needs its own prefix, and it shares the limit of
     32 background runs.
  4. Frontend: an entry in `RUNNER_TYPES` with `type`, `bpmnType` `bpmn:StartEvent` and the event definition that
     makes it (`runner-types.ts`; the timer and webhook starts are the examples), a process setting for the on/off switch if
     any (`frontend/src/app/setting-fields.ts`), and a colour in `STYLE_OF`. The `io-specs.json` check of step 5 applies.

A new `runner:*` attribute must not clash with a BPMN property of any element type that moddle may create, not only
the element it is used on: `runner:body` (old `send_mail`) clashed with `bpmn:Expression#body`, used by a timer's
`bpmn:timeCycle`, and had to be undeclared.

Security rules for new elements:

- **Who may run it:** one rule, `canRun` in `main.go`, which every trigger asks (manual run, timer, webhook): an
  editor may run a process, only an admin one that `reachesScript`. A new element that runs commands on the machine
  must count in `reachesScript`, so it stays admin-only like `run_bash_ps`. Nothing else needs a copy of the rule:
  the engine lowers the rights per called process in `callee` (`engine.go`, the admin right passes only if the callee's
  last saver is an admin now), and `walk` refuses a script step without admin rights as a backstop. Do not add
  another check beside these.
- **Network connections:** anything that opens one must dial through `outboundDial` (`outbound.go`), with the
  context of the run (`withOutbound`). It refuses internal addresses that the admin did not allow and checks the IP
  address that is really dialled, so redirects and DNS tricks are covered. `http_request` and `ai_prompt` use
  `outboundTransport`; SMTP and IMAP call `outboundDial` themselves. A plain `net.Dial` or `http.Get` would bypass
  the filter. Add the element to the list in [Outbound allow-list](configuration.md#outbound-allow-list).
- Network credentials go in the secrets store, through `r.secret(name, host)`.
- Never put data values into shell command text; pass them as environment variables.
