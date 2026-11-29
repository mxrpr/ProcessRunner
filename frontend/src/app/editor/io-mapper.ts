import { NgTemplateOutlet } from '@angular/common';
import {
  afterRenderEffect,
  Component,
  computed,
  ElementRef,
  input,
  model,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { badName, InputRow, inputRows, OutputRow, outputRows } from './io-panel';
import { Io, KEY_RE, setFixedOutput, setInput, setOutputAt } from './runner-io';
import { RunnerTypeDef } from './runner-types';

/** One input or output of the element, as a row of the mapper. Ids: in:<name>, out:<fixed name> or out:#<index>. */
type Port = {
  id: string;
  label: string;
  /** The data key it is mapped to ('' = none). */
  key: string;
  connected: boolean;
  /** The text or calculation of an input that reads no data key. */
  literal: string;
  /** A raw input (a script) takes text only. */
  mappable: boolean;
  /** Its mapping as text: "← key", "= “Hi” (fixed text)", "→ key", "not set", "not saved". */
  summary: string;
  /** What a fixed output holds (RunnerTypeDef.outputHints). */
  hint?: string;
} & ({ kind: 'in'; row: InputRow } | { kind: 'out'; row: OutputRow });

interface Line {
  kind: 'in' | 'out';
  d: string;
}

const KEY = 'key:';

/** The mapping of an input as text, for the inline list, the dialog and the "Fixed text" choice. */
function inSummary(row: InputRow): string {
  const { source, value } = row.in;
  if (source === 'data') return '← ' + value;
  if (!value) return 'not set';
  return source === 'calc' ? `= ${value} (calculation)` : `= “${value}” (fixed text)`;
}

/**
 * The parameter mapping of an element. Inline (the Properties panel, which is narrow): one row per input and output
 * with its mapping as text and a select of the data keys. Large view, a modal dialog: three columns (inputs, data
 * keys, outputs) with lines between them; connect by drag and drop, or by selecting a port and then a data key.
 * Both emit the whole new io on every change and use the same ports. It only maps the existing ports: texts,
 * calculations and new inputs and outputs are edited in io-panel ("Fixed text…" asks for it with editValues).
 * `open` opens the dialog (its button, or the editor for the context pad and a double-click) and turns false when
 * it closes.
 */
@Component({
  selector: 'app-io-mapper',
  imports: [NgTemplateOutlet],
  host: { '(window:resize)': 'draw()' },
  template: `
    <!-- Not rendered while the dialog shows the same ports and keys, so no control is there twice. -->
    @if (!open()) {
      <div class="mapper-inline">
        @if (inPorts().length) {
          <h4>{{ inTitle() }}</h4>
          @for (p of inPorts(); track p.id) {
            <ng-container *ngTemplateOutlet="inlineRow; context: { $implicit: p }" />
          }
        }
        @if (outPorts().length) {
          <h4>Outputs</h4>
          @for (p of outPorts(); track p.id) {
            <ng-container *ngTemplateOutlet="inlineRow; context: { $implicit: p }" />
          }
        }
        @if (!inPorts().length && !outPorts().length) {
          <p class="hint">No inputs or outputs yet.</p>
        }
        @if (!disabled()) {
          <ng-container *ngTemplateOutlet="addKeyRow" />
        }
        <button class="btn btn-secondary btn-sm" (click)="open.set(true)">Open large view</button>
      </div>
    }
    <dialog #dialog class="io-mapper" aria-label="Map data" (close)="closed()">
      @if (open()) {
        <div class="mapper-head">
          <h3>Map data: {{ def().title }}</h3>
          <button class="btn btn-ghost btn-sm" aria-label="Close" (click)="dialog.close()">
            ✕
          </button>
        </div>
        @if (!disabled()) {
          <p class="hint">
            Drag a data key onto an input or output, or the other way round. Or select an input or
            output, then a data key.
          </p>
        }
        <div #wrap class="mapper">
          <svg class="mapper-lines" aria-hidden="true">
            <defs>
              @for (k of kinds; track k) {
                <marker
                  [attr.id]="'mapper-arrow-' + k"
                  [attr.class]="'mapper-arrow-' + k"
                  viewBox="0 0 10 10"
                  refX="9"
                  refY="5"
                  markerWidth="7"
                  markerHeight="7"
                  orient="auto"
                >
                  <path d="M0 0L10 5L0 10z" />
                </marker>
              }
            </defs>
            @for (l of lines(); track $index) {
              <path
                [attr.class]="'mapper-line mapper-line-' + l.kind"
                [attr.d]="l.d"
                [attr.marker-end]="'url(#mapper-arrow-' + l.kind + ')'"
              />
            }
          </svg>
          <div class="mapper-col">
            <h4>{{ inTitle() }}</h4>
            @for (p of inPorts(); track p.id) {
              <ng-container *ngTemplateOutlet="port; context: { $implicit: p }" />
            } @empty {
              <p class="hint">No inputs.</p>
            }
          </div>
          <div class="mapper-col">
            <h4>Process data</h4>
            @for (k of dataKeys(); track k.key) {
              <div
                class="mapper-row"
                [attr.data-row]="KEY + k.key"
                [draggable]="!disabled()"
                (dragstart)="dragStart(KEY + k.key, $event)"
                (dragover)="dragOver(true, $event)"
                (dragend)="dragging = ''"
                (drop)="drop(KEY + k.key, $event)"
              >
                @if (disabled()) {
                  <span class="mapper-label">{{ k.key }}</span>
                } @else {
                  <button
                    class="mapper-label"
                    [attr.aria-label]="'Data key ' + k.key"
                    (click)="pickKey(k.key)"
                  >
                    {{ k.key }}
                  </button>
                }
                @if (k.isNew) {
                  <span class="badge badge-running">new</span>
                }
              </div>
            } @empty {
              <p class="hint">No data keys.</p>
            }
            @if (!disabled()) {
              <ng-container *ngTemplateOutlet="addKeyRow" />
            }
          </div>
          <!-- Set data has no outputs: each row is saved to the data key of its name. -->
          @if (!def().assign) {
            <div class="mapper-col">
              <h4>Outputs</h4>
              @for (p of outPorts(); track p.id) {
                <ng-container *ngTemplateOutlet="port; context: { $implicit: p }" />
              } @empty {
                <p class="hint">No outputs.</p>
              }
            </div>
          }
        </div>
      }
    </dialog>

    <ng-template #addKeyRow>
      <div class="row io-add">
        <input
          #newKey
          aria-label="New data key"
          placeholder="new data key"
          (keydown.enter)="addKey(newKey)"
        />
        <button class="btn btn-secondary btn-sm" (click)="addKey(newKey)">Add key</button>
      </div>
      @if (error()) {
        <p class="error" role="alert">{{ error() }}</p>
      }
    </ng-template>

    <ng-template #inlineRow let-p>
      <div class="mapper-row">
        <span class="mapper-label">{{ p.label }}</span>
        @if (p.hint) {
          <span class="hint">({{ p.hint }})</span>
        }
        <span class="mapper-value" [title]="p.summary">{{ p.summary }}</span>
        @if (!disabled() && p.mappable) {
          <select
            [attr.aria-label]="p.label + (p.kind === 'in' ? ': read from' : ': save to')"
            (change)="choose(p, $event)"
          >
            @if (p.kind === 'in') {
              <option value="" [selected]="!p.connected && !p.literal">(not set)</option>
              <option value="text" [selected]="!p.connected && !!p.literal">
                {{ p.literal ? p.summary : fixedChoice() }}
              </option>
            } @else {
              <option value="" [selected]="!p.connected">(not saved)</option>
            }
            @for (k of dataKeys(); track k.key) {
              <option [value]="KEY + k.key" [selected]="p.connected && p.key === k.key">
                {{ p.kind === 'in' ? '← ' : '→ ' }}{{ k.key }}
              </option>
            }
          </select>
        }
      </div>
    </ng-template>

    <ng-template #port let-p>
      <div
        class="mapper-row"
        [class.selected]="selected() === p.id"
        [attr.data-row]="p.id"
        [draggable]="!disabled() && p.mappable"
        (dragstart)="dragStart(p.id, $event)"
        (dragover)="dragOver(false, $event)"
        (dragend)="dragging = ''"
        (drop)="drop(p.id, $event)"
      >
        @if (disabled() || !p.mappable) {
          <span class="mapper-label">{{ p.label }}</span>
        } @else {
          <button
            class="mapper-label"
            [attr.aria-label]="(p.kind === 'in' ? 'Input ' : 'Output ') + p.label"
            [attr.aria-pressed]="selected() === p.id"
            (click)="pick(p.id)"
          >
            {{ p.label }}
          </button>
        }
        <span class="mapper-value" [title]="p.summary">{{ p.summary }}</span>
        @if (p.connected && !disabled()) {
            <button
              class="btn btn-ghost btn-sm"
              [attr.aria-label]="'Disconnect ' + p.label"
              (click)="connect(p.id, '')"
            >
              ✕
            </button>
        }
      </div>
    </ng-template>
  `,
})
export class IoMapper {
  readonly def = input.required<RunnerTypeDef>();
  readonly io = input.required<Io>();
  /** Keys of the process's data. */
  readonly keys = input<string[]>([]);
  readonly disabled = input(false);
  readonly changed = output<Io>();
  /** "Fixed text…" was chosen for an input: its text is typed in io-panel. */
  readonly editValues = output<void>();

  protected readonly KEY = KEY;
  protected readonly kinds = ['in', 'out'];
  protected fixedChoice = computed(() => (this.def().assign ? 'Value or calculation…' : 'Fixed text…'));
  protected inTitle = computed(() => {
    if (this.def().assign) return 'Values to set';
    return this.def().type === 'stop' ? 'Return values' : 'Inputs';
  });
  private dialog = viewChild.required<ElementRef<HTMLDialogElement>>('dialog');
  private wrap = viewChild<ElementRef<HTMLElement>>('wrap');
  readonly open = model(false);
  /** The id of the port picked for click-to-connect, or ''. */
  protected selected = signal('');
  /** Keys typed in "New data key": an output may save to a key that is not in the data yet. */
  private added = signal<string[]>([]);
  protected lines = signal<Line[]>([]);
  error = signal('');
  /** The id of the row being dragged; the drag stays inside this dialog, so no dataTransfer payload is read. */
  protected dragging = '';

  protected inPorts = computed<Port[]>(() =>
    inputRows(this.def(), this.io()).map((row) => {
      const data = row.in.source === 'data';
      return {
        kind: 'in',
        row,
        id: 'in:' + row.name,
        label: row.label,
        key: data ? row.in.value : '',
        connected: data,
        literal: data ? '' : row.in.value,
        mappable: !row.raw,
        summary: inSummary(row),
      };
    }),
  );

  protected outPorts = computed<Port[]>(() =>
    this.def().assign
      ? []
      : outputRows(this.def(), this.io()).map((row) => ({
          kind: 'out',
          row,
          id: row.fixed ? 'out:' + row.fixed : 'out:#' + row.index,
          label: row.label,
          key: row.key,
          connected: !!row.key,
          literal: '',
          mappable: true,
          summary: row.key ? '→ ' + row.key : 'not saved',
          hint: row.hint,
        })),
  );

  /** The data keys, plus the keys the io or "New data key" names that the data has not (yet): marked new. */
  protected dataKeys = computed(() => {
    const known = new Set(this.keys());
    const used = [...this.inPorts(), ...this.outPorts()].map((p) => p.key).filter((k) => k);
    return [...new Set([...this.keys(), ...this.added(), ...used])]
      .sort((a, b) => a.localeCompare(b))
      .map((key) => ({ key, isNew: !known.has(key) }));
  });

  constructor() {
    // The write phase runs before draw below, so the rows are measured in the shown dialog.
    afterRenderEffect({
      write: () => {
        const dialog = this.dialog().nativeElement;
        if (this.open() && !dialog.open) dialog.showModal();
      },
    });
    // Lines follow the rows: redrawn after each render that changed the ports or keys (and on window resize).
    afterRenderEffect(() => {
      this.inPorts();
      this.outPorts();
      this.dataKeys();
      this.draw();
    });
  }

  /** Closed by the button or Escape: the next open starts clean. */
  protected closed() {
    this.open.set(false);
    this.selected.set('');
    this.added.set([]);
    this.error.set('');
  }

  /** Measures the rows and draws data -> input and output -> data lines, in coordinates of the wrapper. */
  protected draw() {
    const wrap = this.wrap()?.nativeElement;
    if (!wrap) return;
    const box = wrap.getBoundingClientRect();
    const rects = new Map<string, DOMRect>();
    for (const el of wrap.querySelectorAll<HTMLElement>('[data-row]'))
      rects.set(el.dataset['row'] ?? '', el.getBoundingClientRect());
    const lines: Line[] = [];
    for (const p of [...this.inPorts(), ...this.outPorts()]) {
      const port = rects.get(p.id);
      const key = rects.get(KEY + p.key);
      if (!p.key || !port || !key) continue;
      const [from, to] = p.kind === 'in' ? [key, port] : [port, key];
      // Inputs sit left of the keys and outputs right of them, so a line runs from a left edge to a right edge.
      const x1 = from.left - box.left;
      const x2 = to.right - box.left;
      const y1 = from.top + from.height / 2 - box.top;
      const y2 = to.top + to.height / 2 - box.top;
      const mid = (x1 + x2) / 2;
      lines.push({ kind: p.kind, d: `M${x1} ${y1}C${mid} ${y1} ${mid} ${y2} ${x2} ${y2}` });
    }
    this.lines.set(lines);
  }

  protected pick(id: string) {
    this.selected.set(this.selected() === id ? '' : id);
  }

  protected pickKey(key: string) {
    if (this.selected()) this.connect(this.selected(), key);
  }

  /** Maps port id to data key; '' disconnects it (an input goes back to empty text). */
  protected connect(id: string, key: string) {
    const p = [...this.inPorts(), ...this.outPorts()].find((x) => x.id === id);
    if (!p || !p.mappable || this.disabled()) return;
    const io = this.io();
    let next: Io;
    if (p.kind === 'in') {
      const patch = key ? { source: 'data', value: key } : { source: 'text', value: '' };
      next = setInput(this.def(), io, p.row.name, patch);
    } else {
      next = p.row.fixed ? setFixedOutput(io, p.row.fixed, key) : setOutputAt(io, p.row.index, key);
    }
    this.selected.set('');
    this.error.set('');
    this.changed.emit(next);
  }

  /** An inline select: a data key connects, "(not set)" / "(not saved)" disconnects, "Fixed text…" asks io-panel. */
  protected choose(p: Port, event: Event) {
    const value = (event.target as HTMLSelectElement).value;
    if (value.startsWith(KEY)) return this.connect(p.id, value.slice(KEY.length));
    if (!value || p.connected) this.connect(p.id, '');
    if (value === 'text') this.editValues.emit();
  }

  protected addKey(field: HTMLInputElement) {
    const key = field.value.trim();
    if (!KEY_RE.test(key)) return this.error.set(badName(key));
    if (this.dataKeys().some((k) => k.key === key))
      return this.error.set(`Data key "${key}" exists already.`);
    field.value = '';
    this.error.set('');
    this.added.update((keys) => [...keys, key]);
  }

  protected dragStart(id: string, event: DragEvent) {
    this.dragging = id;
    // Firefox starts a drag only with some data set.
    event.dataTransfer?.setData('text/plain', id);
  }

  /** Allows a drop of a key on a port, or of a port on a key. */
  protected dragOver(onKey: boolean, event: DragEvent) {
    if (this.dragging && this.dragging.startsWith(KEY) !== onKey) event.preventDefault();
  }

  protected drop(target: string, event: DragEvent) {
    event.preventDefault(); // else Firefox opens the dropped text
    const ends = [this.dragging, target];
    this.dragging = '';
    const key = ends.find((id) => id.startsWith(KEY));
    const port = ends.find((id) => id && !id.startsWith(KEY));
    if (key && port) this.connect(port, key.slice(KEY.length));
  }
}
