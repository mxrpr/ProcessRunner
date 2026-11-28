import { Component, computed, input, linkedSignal, output, signal } from '@angular/core';
import { InputDef, RunnerTypeDef } from './runner-types';
import { Io, IoIn, KEY_RE, setFixedOutput, setInput, setOutputAt } from './runner-io';

interface InputRow extends InputDef {
  in: IoIn;
  extra: boolean;
}

interface OutputRow {
  label: string;
  key: string;
  /** Index in io.out, -1 for a fixed output that is not saved. */
  index: number;
  /** A fixed output (by name); the others are user-named rows. */
  fixed?: string;
}

/** Inputs and Outputs cards of the selected element (Set data: one Values to set card); emits the whole new io on every edit. */
@Component({
  selector: 'app-io-panel',
  template: `
    <details class="settings-card" open>
      <summary class="settings-card-title">{{ def().assign ? 'Values to set' : 'Inputs' }}</summary>
      @if (def().assign && inputRows().length) {
        <p class="hint io-hint">Data key · Kind · Value</p>
      }
      @for (p of inputRows(); track p.name) {
        <div class="io-param">
          <div class="io-head">
            <span>{{ p.label }}</span>
            @if (!p.raw) {
              <select
                class="io-source"
                [attr.aria-label]="p.label + ': source'"
                (change)="setSource(p.name, $event)"
                [disabled]="disabled()"
              >
                <option value="text" [selected]="p.in.source === 'text'">
                  {{ def().assign ? 'value' : 'text' }}
                </option>
                <option value="data" [selected]="p.in.source === 'data'">
                  {{ def().assign ? 'copy of data key' : 'data key' }}
                </option>
                @if (def().assign) {
                  <option value="calc" [selected]="p.in.source === 'calc'">calculation</option>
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
          Rows run top to bottom; a row can use values set above it. Calculation: + - * / % and ( )
          with numbers and {{ '\${key}' }}.
        </p>
      }
      @if (def().extraInputs && !disabled()) {
        <div class="row io-add">
          <input #newIn [placeholder]="extraInHint()" aria-label="New input name" />
          <button class="btn btn-secondary btn-sm" (click)="addInput(newIn)">
            {{ def().assign ? 'Add value' : 'Add input' }}
          </button>
        </div>
      }
    </details>
    <!-- Set data has no outputs: each row is saved to the data key of its name. -->
    @if (!def().assign) {
      <details class="settings-card" open>
        <summary class="settings-card-title">Outputs</summary>
        <p class="hint io-hint">Data key to save each output to; empty = not saved.</p>
        @for (o of outputRows(); track $index) {
          <div class="io-param">
            <div class="io-head">
              <span>{{ o.label }}</span>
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
            <input #newOut [placeholder]="addOutHint()" aria-label="New output name" />
            <button class="btn btn-secondary btn-sm" (click)="addOutput(newOut)">
              {{ def().kv ? 'Add key=value output' : 'Add output' }}
            </button>
          </div>
        }
        @if (!outputRows().length && !def().kv && !def().extraOutputs) {
          <p class="empty">No outputs.</p>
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
  `,
})
export class IoPanel {
  readonly def = input.required<RunnerTypeDef>();
  readonly io = input.required<Io>();
  /** Keys of the process's data, offered in the key fields; any other valid key can be typed. */
  readonly keys = input<string[]>([]);
  readonly disabled = input(false);
  readonly changed = output<Io>();
  error = signal('');

  protected inputRows = computed<InputRow[]>(() => {
    const { inputs } = this.def();
    const io = this.io();
    const fixed = inputs.map((p) => ({
      ...p,
      extra: false,
      in: io.in.find((i) => i.name === p.name) ?? { name: p.name, source: 'text', value: '' },
    }));
    const extra = io.in
      .filter((i) => !inputs.some((p) => p.name === i.name))
      .map((i) => ({ name: i.name, label: i.name, extra: true, in: i }));
    return [...fixed, ...extra];
  });

  protected outputRows = computed<OutputRow[]>(() => {
    const { outputs } = this.def();
    const io = this.io();
    const fixed = outputs.map((name) => {
      const index = io.out.findIndex((o) => o.name === name);
      return { label: name, fixed: name, index, key: io.out[index]?.key ?? '' };
    });
    const named = io.out
      .map((o, index) => ({ ...o, index }))
      .filter((o) => !outputs.includes(o.name) && o.name !== 'kv:*')
      .map((o) => ({
        label: o.name.startsWith('kv:') ? `line ${o.name.slice(3)}=…` : `${o.name} →`,
        key: o.key,
        index: o.index,
      }));
    return [...fixed, ...named];
  });

  protected saveAll = computed(() => this.io().out.some((o) => o.name === 'kv:*'));

  protected extraInHint = computed(() => {
    if (this.def().type === 'call_process' || this.def().type === 'for_each')
      return 'key in the called process';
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
    this.emit({ ...this.io(), in: [...this.io().in, { name, source: 'text', value: '' }] });
  }

  /** Adds kv:<name> (bash, AI), json:<path>, header:<Name> or query:<name> (HTTP, webhook), or a callee key
   * (call; one callee key may go to several caller keys). */
  protected addOutput(field: HTMLInputElement) {
    const n = field.value.trim();
    if (!KEY_RE.test(n)) return this.error.set(badName(n));
    const prefix = this.def().kv ? 'kv:' : this.prefix();
    const name = prefix + n;
    const out = this.io().out;
    if (prefix && out.some((o) => o.name === name))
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

function badName(name: string): string {
  return `"${name}" is not a valid name: 1-64 characters of A-Z a-z 0-9 _ . -`;
}
