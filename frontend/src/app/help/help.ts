import { afterRenderEffect, Component, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { styleKeyOf, STYLES } from '../editor/element-style';
import { RUNNER_TYPES, RunnerTypeDef } from '../editor/runner-types';
import { ELEMENT_HELP } from './element-help';
import { helpId } from './help-link';

/** The inputs of a type as shown in its help, from RUNNER_TYPES so they stay in sync. */
function inputsOf(t: RunnerTypeDef): string[] {
  const fixed = t.inputs.map((i) => `${i.name}: ${i.label}${i.raw ? ' (text only)' : ''}`);
  if (!t.extraInputs) return fixed;
  return [...fixed, t.assign ? 'one row per data key to set' : 'inputs you name'];
}

function outputsOf(t: RunnerTypeDef): string[] {
  const fixed = t.outputs.map((o) => (t.outputHints?.[o] ? `${o}: ${t.outputHints[o]}` : o));
  const kv = t.kv ? ['kv:<name>', 'kv:*'] : [];
  const prefixed = (t.outputPrefixes ?? []).map((p) => p + '<name>');
  return [...fixed, ...kv, ...prefixed, ...(t.extraOutputs ? ['outputs you name'] : [])];
}

const ELEMENTS = RUNNER_TYPES.map((def) => ({
  def,
  id: helpId(def.type),
  color: STYLES[styleKeyOf(def.type)].stroke,
  help: ELEMENT_HELP[def.type],
  inputs: inputsOf(def),
  outputs: outputsOf(def),
}));

/** Help page: how the editor works, the process data and every element type (facts from README.md). */
@Component({
  selector: 'app-help',
  imports: [RouterLink],
  template: `
    <div class="help">
      <h1>Help</h1>
      <nav aria-label="Help contents">
        <a routerLink="/help" fragment="editor">How the editor works</a> ·
        <a routerLink="/help" fragment="data">Data</a> ·
        <a routerLink="/help" fragment="elements">Elements</a>
      </nav>

      <section id="editor">
        <h2>How the editor works</h2>
        <p>
          A process is a diagram that starts at a start element, follows the arrows from element to
          element and ends at a stop element. Open a process on the Processes page.
        </p>
        <h3>Drawing</h3>
        <ul>
          <li>
            The <b>palette</b> on the left of the canvas has the hand tool, the connect tool, one
            entry per element type and the comment. Click or drag an entry onto the canvas.
          </li>
          <li>
            Click an element to select it. Its <b>context pad</b> appears next to it: connect (drag
            the arrow to the next element), delete, append the next element of any type, and
            <b>Map data</b>.
          </li>
          <li>
            The <b>Legend</b> (bottom left) lists the colours of the element categories. The
            <b>Process data</b> box (top right) shows the process's data keys and values.
          </li>
          <li>
            Under each element a badge shows what it reads and writes, e.g.
            <code>in: url ← api_url</code> and <code>out: status → http_status</code>.
            <b>Data flow</b> in the toolbar turns dashed lines on or off from the element that
            writes a data key to each element that reads it.
          </li>
          <li>
            Names: double-click the label of an event or gateway, or select a task and press E. A
            comment is edited by double-clicking it.
          </li>
        </ul>
        <h3>The side panel</h3>
        <ul>
          <li>
            <b>Properties</b>: the settings of the selected element; with nothing selected, the
            process settings (mail, AI, log, timer, webhook and more). The <b>?</b> at a heading
            opens this page at that element.
          </li>
          <li>
            <b>Data</b>: the process data, see <a routerLink="/help" fragment="data">Data</a>.
          </li>
          <li><b>Log</b>: the process log, with a level filter.</li>
          <li>
            <b>History</b>: every save is kept as a version. Show one read-only, go back to the
            current one, or restore it (the next save stores it as a new version).
          </li>
        </ul>
        <h3>Saving and running</h3>
        <p>
          <b>Save</b> stores the diagram after checking it; an error is shown in the toolbar.
          <b>Save and run</b> saves, starts a run and shows it: each step with its inputs, outputs,
          error and duration. <b>Runs</b> in the toolbar lists the runs of the process; the Runs
          page in the menu lists all runs.
        </p>
        <h3 id="map-data">Map data</h3>
        <p>
          Each element reads its <b>inputs</b> from the process data and writes its
          <b>outputs</b> to it. Nothing is written unless it is mapped. The Properties tab shows the
          mapping first, one row per input and output with its mapping as text:
          <code>← key</code> reads a data key, <code>= “text” (fixed text)</code> is a text,
          <code>→ key</code> saves an output, <code>not saved</code> does not. Open the large view
          with <b>Open large view</b>, the <b>Map data</b> entry of the context pad, or a
          double-click on the element: inputs, data keys and outputs in three columns, connected by
          drag and drop or by selecting a port and then a key.
        </p>
        <ul>
          <li>
            An input is a fixed text or comes from a data key (a missing key fails the step). In a
            text,
            <code>{{ '\${key}' }}</code> is replaced by the data value of key. Set data rows can
            also be a calculation. The script of a script step and the condition of If and Else are
            text only, used as written.
          </li>
          <li>
            <b>Values and advanced</b>, below the mapping, is where fixed texts and calculations are
            typed and inputs and outputs are added.
          </li>
          <li>
            The parameters of a Start (data keys the process expects) and the return values of a
            Stop are a note for whoever calls the process; the engine ignores them. When a Call
            process or For each names a process, the editor offers them as names for its new inputs
            and outputs.
          </li>
        </ul>
      </section>

      <section id="data">
        <h2>Data</h2>
        <p>
          Each process has its own data: a flat map of keys to text values. A run reads and writes
          the data of the process it runs; a called process works on its own data. Edit the data on
          the editor's Data tab. A key is 1-64 characters of <code>A-Z a-z 0-9 _ . -</code>.
        </p>
        <p>
          The data of a process that reaches a script step (also through called processes) is for
          admins only, because scripts read it.
        </p>
      </section>

      <section id="elements">
        <h2>Elements</h2>
        @for (e of elements; track e.id) {
          <section class="card" [id]="e.id">
            <h3>
              <span
                class="help-icon"
                [class]="e.def.icon"
                [style.color]="e.color"
                aria-hidden="true"
              ></span>
              {{ e.def.title }}
            </h3>
            <p>{{ e.help.does }}</p>
            <p><b>Inputs:</b> {{ e.inputs.length ? '' : 'none' }}</p>
            @if (e.inputs.length) {
              <ul>
                @for (i of e.inputs; track i) {
                  <li>{{ i }}</li>
                }
              </ul>
            }
            <p><b>Outputs:</b> {{ e.outputs.length ? '' : 'none' }}</p>
            @if (e.outputs.length) {
              <ul>
                @for (o of e.outputs; track o) {
                  <li>{{ o }}</li>
                }
              </ul>
            }
            @for (r of e.help.rules; track $index) {
              <p>{{ r }}</p>
            }
          </section>
        }
        <section class="card" id="el-comment">
          <h3>Comment</h3>
          <p>
            A free text note anywhere on the diagram. It needs no connection and the engine ignores
            it. Double-click it to edit its text.
          </p>
        </section>
      </section>
    </div>
  `,
})
export class Help {
  protected elements = ELEMENTS;
  private fragment = toSignal(inject(ActivatedRoute).fragment);

  constructor() {
    // The app scrolls in <main>, not the window, so the router's anchor scrolling does not reach the section.
    afterRenderEffect(() => {
      const id = this.fragment();
      if (id) document.getElementById(id)?.scrollIntoView();
    });
  }
}
