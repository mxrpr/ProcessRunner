import { Component, computed, input, linkedSignal, output, signal } from '@angular/core';
import { InputDef, RunnerTypeDef } from './runner-types';
import { Io, IoIn, KEY_RE, setFixedOutput, setInput, setOutputAt } from './runner-io';

export interface InputRow extends InputDef {
  in: IoIn;
  extra: boolean;
}

export interface OutputRow {
  label: string;
  key: string;
  /** Index in io.out, -1 for a fixed output that is not saved. */
  index: number;
  /** A fixed output (by name); the others are user-named rows. */
  fixed?: string;
  /** What a fixed output holds (RunnerTypeDef.outputHints). */
  hint?: string;
}

/** The input rows of an element: its fixed inputs (mapped or not), then its user-named (extra) inputs. */
export function inputRows(def: RunnerTypeDef, io: Io): InputRow[] {
  const fixed = def.inputs.map((p) => ({
    ...p,
    extra: false,
    in: io.in.find((i) => i.name === p.name) ?? { name: p.name, source: 'text', value: '' },
  }));
  const extra = io.in
    .filter((i) => !def.inputs.some((p) => p.name === i.name))
    .map((i) => ({ name: i.name, label: i.name, extra: true, in: i }));
  return [...fixed, ...extra];
}

/** The output rows of an element: its fixed outputs (saved or not), then the user-named ones; kv:* is not a row. */
export function outputRows(def: RunnerTypeDef, io: Io): OutputRow[] {
  const fixed = def.outputs.map((name) => {
    const index = io.out.findIndex((o) => o.name === name);
    const hint = def.outputHints?.[name];
    return { label: name, fixed: name, index, key: io.out[index]?.key ?? '', hint };
  });
  const named = io.out
    .map((o, index) => ({ ...o, index }))
    .filter((o) => !def.outputs.includes(o.name) && o.name !== 'kv:*')
    .map((o) => ({
      label: o.name.startsWith('kv:') ? `line ${o.name.slice(3)}=…` : `${o.name} →`,
      key: o.key,
      index: o.index,
    }));
  return [...fixed, ...named];
}

/** Inputs and Outputs cards of the selected element (Set data: one Values to set card); emits the whole new io on every edit. */
@Component({
  selector: 'app-io-panel',
  template: `
    <!-- No card for a side without parameters: a start has no inputs, a stop or a gateway no outputs. -->
    @if (def().inputs.length || def().extraInputs) {
      <details class="settings-card" open>
        <summary class="settings-card-title">{{ inTitle() }}</summary>
        @if (def().assign && inputRows().length) {
          <p class="hint io-hint">Data key · Kind · Value</p>
        }
        @for (p of inputRows(); track p.name) {
          <div class="io-param">
            <div class="io-head">
              <span>{{ p.label }}</span>
              @if (!p.raw) {
                <span aria-hidden="true">=</span>
                <select
                  class="io-source"
                  [attr.aria-label]="p.label + ': where the value comes from'"
                  (change)="setSource(p.name, $event)"
                  [disabled]="disabled()"
                >
                  <option value="text" [selected]="p.in.source === 'text'">
                    {{ def().assign ? 'Fixed value' : 'Fixed text' }}
                  </option>
                  <option value="data" [selected]="p.in.source === 'data'">
                    {{ def().assign ? 'Copy of data key' : 'From data key' }}
                  </option>
                  @if (def().assign) {
                    <option value="calc" [selected]="p.in.source === 'calc'">Calculation</option>
                  }
                </select>
              }
              @if (p.extra) {
                <button
                  class="btn btn-ghost btn-sm"
                  [attr.aria-label]="'Remove input ' + p.name"
                  (click)="removeInput(p.name)"
                  [disabled]="disabled()"
                >
                  ✕
                </button>
              }
            </div>
            @if (p.in.source === 'data') {
              <input
                list="io-data-keys"
                placeholder="data key"
                [attr.aria-label]="p.label + ': data key'"
                [value]="p.in.value"
                (change)="setValue(p.name, $event, true)"
                [disabled]="disabled()"
              />
            } @else if (p.rows) {
              <textarea
                [rows]="p.rows"
                [attr.aria-label]="p.label"
                [value]="p.in.value"
                (change)="setValue(p.name, $event, false)"
                [disabled]="disabled()"
              ></textarea>
            } @else {
              <input
                [attr.aria-label]="p.label"
                [placeholder]="p.in.source === 'calc' ? 'e.g. (\${a} + 2) * \${b}' : ''"
                [value]="p.in.value"
                (change)="setValue(p.name, $event, false)"
                [disabled]="disabled()"
              />
            }
          </div>
        } @empty {
          <p class="empty">{{ def().assign ? 'No values.' : 'No inputs.' }}</p>
        }
        @if (def().assign) {
          <p class="hint io-hint">
            Rows run top to bottom; a row can use values set above it. Calculation: + - * / % and (
            ) with numbers and {{ '\${key}' }}.
          </p>
        }
        @if (def().extraInputs && !disabled()) {
          <div class="row io-add">
            <input
              #newIn
              list="io-new-in"
              [placeholder]="extraInHint()"
              aria-label="New input name"
            />
            <button class="btn btn-secondary btn-sm" (click)="addInput(newIn)">
              {{ def().assign ? 'Add value' : isStop() ? 'Add return value' : 'Add input' }}
            </button>
          </div>
        }
      </details>
    }
    <!-- Set data has no outputs: each row is saved to the data key of its name. -->
    @if (
      !def().assign &&
      (def().outputs.length || def().kv || def().extraOutputs || def().outputPrefixes)
    ) {
      <details class="settings-card" open>
        <summary class="settings-card-title">{{ isStart() ? 'Parameters' : 'Outputs' }}</summary>
        @if (isStart()) {
          <p class="hint io-hint">
            Data keys the process expects when it is started or called. Only a note for callers:
            nothing is written.
          </p>
        } @else {
          <p class="hint io-hint">Data key to save each output to; empty = not saved.</p>
        }
        @for (o of outputRows(); track $index) {
          <div class="io-param">
            <div class="io-head">
              <span>{{ o.label }}</span>
              @if (o.hint) {
                <span class="hint">({{ o.hint }})</span>
              }
              <span class="hint">→ save to data key</span>
              @if (!o.fixed) {
                <button
                  class="btn btn-ghost btn-sm"
                  [attr.aria-label]="'Remove output ' + o.label"
                  (click)="removeOutput(o.index)"
                  [disabled]="disabled()"
                >
                  ✕
                </button>
              }
            </div>
            <input
              list="io-data-keys"
              placeholder="(not saved)"
              [attr.aria-label]="o.label + ': data key'"
              [value]="o.key"
              (change)="setOutput(o, $event)"
              [disabled]="disabled()"
            />
          </div>
        }
        @if (def().kv) {
          <label class="check io-param">
            <input
              type="checkbox"
              [checked]="saveAll()"
              (change)="toggleAll($event)"
              [disabled]="disabled()"
            />
            Save all key=value lines under their own names
          </label>
        }
        @if ((def().kv || def().extraOutputs || def().outputPrefixes) && !disabled()) {
          <div class="row io-add">
            @if (prefixes().length) {
              <select aria-label="New output kind" (change)="setPrefix($event)">
                @for (p of prefixes(); track p) {
                  <option [value]="p" [selected]="p === prefix()">{{ p || 'callee key' }}</option>
                }
              </select>
            }
            <input
              #newOut
              list="io-new-out"
              [placeholder]="addOutHint()"
              aria-label="New output name"
            />
            <button class="btn btn-secondary btn-sm" (click)="addOutput(newOut)">
              {{ def().kv ? 'Add key=value output' : isStart() ? 'Add parameter' : 'Add output' }}
            </button>
          </div>
        }
      </details>
    }
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <datalist id="io-data-keys">
      @for (k of keys(); track k) {
        <option [value]="k"></option>
      }
    </datalist>
    <datalist id="io-new-in">
      @for (k of newIn(); track k) {
        <option [value]="k"></option>
      }
    </datalist>
    <datalist id="io-new-out">
      @for (k of newOut(); track k) {
        <option [value]="k"></option>
      }
    </datalist>
  `,
})
export class IoPanel {
  readonly def = input.required<RunnerTypeDef>();
  readonly io = input.required<Io>();
  /** Keys of the process's data, offered in the key fields; any other valid key can be typed. */
  readonly keys = input<string[]>([]);
  readonly disabled = input(false);
  /** Names offered for a new input and output: the parameters and return values of a called process. */
  readonly suggestIn = input<string[]>([]);
  readonly suggestOut = input<string[]>([]);
  readonly changed = output<Io>();
  error = signal('');

  protected isStart = computed(() => ['start', 'timer_start'].includes(this.def().type));
  protected isStop = computed(() => this.def().type === 'stop');

  protected inTitle = computed(() => {
    if (this.def().assign) return 'Values to set';
    return this.isStop() ? 'Return values' : 'Inputs';
  });

  protected newIn = computed(() =>
    this.suggestIn().filter((n) => !this.io().in.some((i) => i.name === n)),
  );
  protected newOut = computed(() =>
    this.suggestOut().filter((n) => !this.io().out.some((o) => o.name === n)),
  );

  protected inputRows = computed(() => inputRows(this.def(), this.io()));

  protected outputRows = computed(() => outputRows(this.def(), this.io()));

  protected saveAll = computed(() => this.io().out.some((o) => o.name === 'kv:*'));

  protected extraInHint = computed(() => {
    if (this.def().type === 'call_process' || this.def().type === 'for_each')
      return 'key in the called process';
    if (this.isStop()) return 'data key to return';
    return this.def().assign ? 'data key to set' : 'name (env RUNNER_<NAME>)';
  });

  /** The kinds of a new output: the prefixes, plus '' (a callee key) when the type also has user-named outputs. */
  protected prefixes = computed(() => {
    const d = this.def();
    return d.outputPrefixes ? [...(d.extraOutputs ? [''] : []), ...d.outputPrefixes] : [];
  });

  /** The prefix of the next output (json:, header:, query:, collect: or ''), picked in the add row. */
  protected prefix = linkedSignal(() => this.prefixes()[0] ?? '');

  protected addOutHint = computed(() => {
    if (this.def().kv) return 'key of a key=value line';
    if (this.isStart()) return 'data key the process expects';
    return OUT_HINTS[this.prefix()];
  });

  protected setPrefix(event: Event) {
    this.prefix.set((event.target as HTMLSelectElement).value);
  }

  private emit(io: Io) {
    this.error.set('');
    this.changed.emit(io);
  }

  protected setSource(name: string, event: Event) {
    // A text is no data key: switching starts empty.
    const source = (event.target as HTMLSelectElement).value;
    this.emit(setInput(this.def(), this.io(), name, { source, value: '' }));
  }

  protected setValue(name: string, event: Event, isKey: boolean) {
    const raw = (event.target as HTMLInputElement).value;
    this.emit(setInput(this.def(), this.io(), name, { value: isKey ? raw.trim() : raw }));
  }

  protected setOutput(row: OutputRow, event: Event) {
    const key = (event.target as HTMLInputElement).value.trim();
    const io = this.io();
    this.emit(row.fixed ? setFixedOutput(io, row.fixed, key) : setOutputAt(io, row.index, key));
  }

  protected removeInput(name: string) {
    this.emit({ ...this.io(), in: this.io().in.filter((i) => i.name !== name) });
  }

  protected removeOutput(index: number) {
    this.emit({ ...this.io(), out: this.io().out.filter((_, i) => i !== index) });
  }

  protected toggleAll(event: Event) {
    const out = this.io().out.filter((o) => o.name !== 'kv:*');
    if ((event.target as HTMLInputElement).checked) out.push({ name: 'kv:*', key: '*' });
    this.emit({ ...this.io(), out });
  }

  protected addInput(field: HTMLInputElement) {
    const name = field.value.trim();
    if (!KEY_RE.test(name)) return this.error.set(badName(name));
    if (this.inputRows().some((p) => p.name === name))
      return this.error.set(`Input "${name}" exists already.`);
    field.value = '';
    // A return value is the data key of its name.
    const added = this.isStop()
      ? { name, source: 'data', value: name }
      : { name, source: 'text', value: '' };
    this.emit({ ...this.io(), in: [...this.io().in, added] });
  }

  /** Adds kv:<name> (bash, AI), json:<path>, header:<Name> or query:<name> (HTTP, webhook), a callee key
   * (call; one callee key may go to several caller keys) or a start parameter. */
  protected addOutput(field: HTMLInputElement) {
    const n = field.value.trim();
    if (!KEY_RE.test(n)) return this.error.set(badName(n));
    const prefix = this.def().kv ? 'kv:' : this.prefix();
    const name = prefix + n;
    const out = this.io().out;
    // Only a call may copy one callee key twice; the backend refuses a second parameter of the same name.
    if ((prefix || this.isStart()) && out.some((o) => o.name === name))
      return this.error.set(`Output "${n}" exists already.`);
    field.value = '';
    // Saved under its own name, unless another output saves to that key already.
    const key = out.some((o) => o.key === n) ? '' : n;
    this.emit({ ...this.io(), out: [...out, { name, key }] });
  }
}

const OUT_HINTS: Record<string, string> = {
  '': 'key in the called process',
  'json:': 'path, e.g. items.0.id',
  'header:': 'header name, e.g. ETag',
  'query:': 'URL parameter, e.g. source',
  'collect:': 'callee key, collected into a JSON array',
};

export function badName(name: string): string {
  return `"${name}" is not a valid name: 1-64 characters of A-Z a-z 0-9 _ . -`;
}
