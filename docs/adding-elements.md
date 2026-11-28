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
   flags `extraIn`/`extraOut` (user-named parameters) and `kv` (`key=value` outputs). Validation, conversion and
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
   and the flags. They must be the same as `ioSpecs`: run `go test -run TestIoSpecsGolden -update` in `backend/`
   to write `app/editor/io-specs.json`, and the frontend test in `runner-types.spec.ts` fails until `RUNNER_TYPES`
   matches it (the Go test fails while the JSON file is older than `ioSpecs`). The palette, the context pad and the Inputs/Outputs cards
   are built from this list. Put the type in a colour category in `STYLE_OF` in `app/editor/element-style.ts`
   (the build fails until you do); it colours the shape on the canvas, its palette icon and the legend.
6. `assets/runner-moddle.json`: declare any new `runner:*` setting attribute, unless its name clashes with a
   built-in BPMN property (as `script`, `from` and `body` do). Leave clashing names undeclared; they still round-trip.
7. `app/editor/editor.ts`: give the new settings a label, and a special input such as a select or textarea if they need one.

**Then:**

8. Add a row to the tables in the [README](../README.md), and an example process to `scripts/seed.py`.
9. Run `./run_tests.sh` and restart the server. Reload the browser, because an open old UI does not know the new element.

Two kinds of element do not fit the recipe above:

- **Branching elements** (`if`, `else`, `switch`) have no `runner:io`. Their settings are on the outgoing
  `bpmn:SequenceFlow`s (`switch`: `runner:condition`, `runner:order`, and the gateway's standard `default`
  attribute, which bpmn-js draws as a slash). `parseBPMN` collects them while it reads the flows and `checkNode`
  puts `Node.Out` in the order the engine follows, so `execNode` only returns the id of the next node. In the
  editor, a selected flow has no entry in `RUNNER_TYPES`; its panel is built from the gateway (`switch-flow.ts`).
- **Elements that run another process** (`call_process`, `for_each`) run in `walk`, not in `execNode`, because the
  nested steps go into the same run log. Reuse `callee`, `nested`, `calleeOutputs` and `copyBack` in `engine.go`,
  and list the type in `Graph.Calls`, so the save check (the callee exists) and `reachesScript` (the admin rule)
  follow it.

A new `runner:*` attribute must not clash with a BPMN property of any element type that moddle may create, not only
the element it is used on: `runner:body` (old `send_mail`) clashed with `bpmn:Expression#body`, used by a timer's
`bpmn:timeCycle`, and had to be undeclared.

Security rules for new elements:

- Anything that runs commands on the machine must stay admin-only, the way `run_bash_ps` is: `reachesScript`
  finds it, `canRun` (`main.go`) is the one rule every trigger asks (manual run, scheduler, webhook), and the
  engine lowers the rights per called process (`callee`) and has a backstop in `walk`.
- Network credentials go in the secrets store.
- Never put data values into shell command text; pass them as environment variables.
