import {
  AfterViewInit,
  Component,
  computed,
  ElementRef,
  inject,
  input,
  OnDestroy,
  signal,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import Modeler from 'bpmn-js/lib/Modeler';
import type { Connection, Element, Label } from 'bpmn-js/lib/model/Types';
import { firstValueFrom } from 'rxjs';
// The old runner:script, runner:from and runner:body are deliberately not declared there: their local names clash
// with bpmn:ScriptTask#script, bpmn:Assignment#from and bpmn:Expression#body (a timer's timeCycle), which moddle
// rejects. Undeclared namespaced attributes live in $attrs, where the conversion on load reads them.
import runnerModdle from '../../assets/runner-moddle.json';
import { Api, Data, errorText, ProcessSummary, ProcessVersion, SecretInfo, Settings } from '../api';
import { HelpLink } from '../help/help-link';
import {
  globalDefault,
  PROCESS_SETTINGS,
  secretChoices,
  SettingField,
  SettingSection,
} from '../setting-fields';
import { Contract, contractOf, dataUse } from './data-flow';
import { DataOverlay } from './data-overlay';
import { STYLES } from './element-style';
import { gridLinesModule } from './grid-lines';
import { HistoryPanel } from './history-panel';
import { ioBadgesModule } from './io-badges';
import { IoMapper } from './io-mapper';
import { IoPanel } from './io-panel';
import { ProcessData } from './process-data';
import { ProcessLog } from './process-log';
import { convertLegacy, createIo, Io, Moddle, ModdleElement, readIo } from './runner-io';
import { RunnerConfig, runnerModule } from './runner-module';
import { runnerRendererModule } from './runner-renderer';
import {
  hasParams,
  NEW_DIAGRAM,
  RunnerTypeDef,
  runnerTypeOf,
  timerDefinition,
} from './runner-types';
import { Branch, branches, conditionProps, switchOf } from './switch-flow';
import { WebhookPanel } from './webhook-panel';

const LABELS: Record<string, string> = {
  shell: 'Shell',
  timeoutSec: 'Timeout (seconds)',
  process: 'Process to call',
  pollSec: 'Poll every (seconds, min 2)',
  authSecret: 'Auth secret (optional)',
  authHeader: 'Auth header',
  authPrefix: 'Auth value prefix',
  op: 'Operation',
  separator: 'Separator (empty = auto: JSON array, else lines or commas)',
  itemKey: 'Callee key of the item',
  indexKey: 'Callee key of the index (0 = first)',
  maxItems: 'Max items (1-1000)',
  timeCycle: 'Schedule',
};

const PLACEHOLDERS: Record<string, string> = {
  authHeader: 'Authorization',
  authPrefix: '"Bearer " for Authorization, else none',
  separator: 'auto',
  itemKey: 'item',
  indexKey: 'index',
  maxItems: '100',
};

/** Transform ops with the labels of the args they use (README "Elements"). */
const TRANSFORM_ARGS: Record<string, string[]> = {
  trim: [],
  upper: [],
  lower: [],
  length: [],
  json: ['Path (e.g. items.0.id)'],
  regex: ['Pattern (result: first group, or the whole match)'],
  split: ['Separator', 'Index (0 = first part)'],
  replace: ['Find', 'Replace with (empty = remove)'],
};

/** The element whose runner:* attributes the panel edits. */
interface Target {
  element: Element;
}

interface Selection extends Target {
  def: RunnerTypeDef;
  /** Its parameter mapping; read once per selection or change, so the panel gets a stable object. */
  io: Io;
}

/** A sequence flow leaving a switch: element is the flow. */
interface FlowSelection extends Target {
  gateway: Element;
  branch: Branch;
}

@Component({
  selector: 'app-editor',
  imports: [
    FormsModule,
    RouterLink,
    ProcessData,
    ProcessLog,
    IoPanel,
    IoMapper,
    DataOverlay,
    HistoryPanel,
    WebhookPanel,
    HelpLink,
  ],
  template: `
    <div class="toolbar">
      <input
        class="name-input"
        [(ngModel)]="name"
        placeholder="Process name"
        aria-label="Process name"
        [disabled]="!api.canEdit() || !!viewing()"
      />
      @if (api.canEdit()) {
        <button
          class="btn btn-secondary"
          (click)="save()"
          [disabled]="busy() || !loaded() || !!viewing()"
        >
          Save
        </button>
        <button
          class="btn btn-primary"
          (click)="run()"
          [disabled]="busy() || !loaded() || !!viewing()"
        >
          Save and run
        </button>
      }
      @if (id() !== 'new') {
        <a class="btn btn-ghost" [routerLink]="['/processes', id(), 'runs']">Runs</a>
      }
      <button
        class="btn btn-ghost"
        [attr.aria-pressed]="dataFlow()"
        title="Dashed lines from the element that writes a data key to each element that reads it"
        (click)="toggleDataFlow()"
      >
        Data flow
      </button>
      <span class="msg" aria-live="polite">{{ message() }}</span>
      @if (error()) {
        <span class="error" role="alert">{{ error() }}</span>
      }
    </div>
    @if (viewing(); as v) {
      <div class="version-banner" role="status">
        Viewing version {{ v.version }} (read-only)
        @if (api.canEdit()) {
          <button class="btn btn-secondary btn-sm" (click)="restore()" [disabled]="busy()">
            Restore this version
          </button>
        }
        <button class="btn btn-ghost btn-sm" (click)="back()" [disabled]="busy()">
          Back to current
        </button>
      </div>
    }
    <div class="editor">
      <!-- bpmn-js appends its canvas after the legend (bottom left) and data (top right), which float above it. -->
      <div #canvas class="canvas" [class.read-only]="!!viewing()">
        <details class="legend" open>
          <summary>Legend</summary>
          <ul>
            @for (s of legend; track s.label) {
              <li>
                <span class="legend-dot" [style.background]="s.stroke"></span>
                {{ s.label }}
              </li>
            }
          </ul>
        </details>
        @if (data(); as d) {
          <app-data-overlay [data]="d" />
        }
      </div>
      <aside class="panel" [class.wide]="tab() === 'log'">
        <div class="tabs" role="tablist">
          <!-- Off while a version is viewed: its fields would edit the read-only diagram. -->
          <button
            role="tab"
            [attr.aria-selected]="tab() === 'props'"
            (click)="showProps()"
            [disabled]="!!viewing()"
          >
            Properties
          </button>
          <button role="tab" [attr.aria-selected]="tab() === 'data'" (click)="tab.set('data')">
            Data
          </button>
          <button role="tab" [attr.aria-selected]="tab() === 'log'" (click)="tab.set('log')">
            Log
          </button>
          @if (id() !== 'new') {
            <button
              role="tab"
              [attr.aria-selected]="tab() === 'history'"
              (click)="tab.set('history')"
            >
              History
            </button>
          }
        </div>
        @if (tab() === 'history') {
          <app-history-panel
            [processId]="id()"
            [viewing]="viewing()?.version"
            [disabled]="busy() || !loaded()"
            (open)="view($event)"
            (failed)="error.set($event)"
          />
        } @else if (tab() === 'data' || tab() === 'log') {
          @if (id() === 'new') {
            <p class="empty">Save the process first.</p>
          } @else if (tab() === 'data') {
            <app-process-data [processId]="id()" (saved)="data.set($event)" />
          } @else {
            <app-process-log [processId]="id()" />
          }
        } @else if (selected(); as sel) {
          <h3>{{ sel.def.title }} <app-help-link [type]="sel.def.type" [title]="sel.def.title" /></h3>
          <!-- One mapper for every runner element, also opened from the canvas (mapData); a switch's is read-only. -->
          <app-io-mapper
            [def]="sel.def"
            [io]="sel.io"
            [keys]="dataKeys()"
            [disabled]="!api.canEdit() || sel.def.type === 'switch'"
            [(open)]="mapping"
            (changed)="writeIo(sel, $event)"
            (editValues)="showValues()"
          />
          @for (f of sel.def.fields; track f) {
            @if (fieldLabel(sel, f); as label) {
              <label>
                {{ label }}
                @switch (f) {
                  @case ('shell') {
                    <select
                      [value]="value(sel, f)"
                      (change)="update(sel, f, $event)"
                      [disabled]="!api.canEdit()"
                    >
                      <option value="" disabled>(not set)</option>
                      <option value="bash">bash</option>
                      <option value="pwsh">pwsh</option>
                    </select>
                  }
                  @case ('pollSec') {
                    <input
                      type="number"
                      min="2"
                      [value]="value(sel, f)"
                      (change)="update(sel, f, $event)"
                      [disabled]="!api.canEdit()"
                    />
                  }
                  @case ('process') {
                    <select (change)="chooseProcess(sel, $event)" [disabled]="!api.canEdit()">
                      <option value="" [selected]="!value(sel, f)" disabled>(not set)</option>
                      @for (p of processes(); track p.id) {
                        <option [value]="p.id" [selected]="p.id === value(sel, f)">
                          {{ p.name }}
                        </option>
                      }
                    </select>
                  }
                  @case ('timeCycle') {
                    <input
                      placeholder="e.g. 10m or */15 * * * *"
                      [value]="schedule(sel)"
                      (change)="setSchedule(sel, $event)"
                      [disabled]="!api.canEdit()"
                    />
                    <span class="hint">
                      An interval (at least 30s: 10m, 1h, 2h30m) or cron in server time: minute hour
                      day month weekday, e.g. */15 * * * * or 0 8 * * 1-5. Runs only when Process
                      settings → Timer → Enable schedule is on.
                    </span>
                  }
                  @case ('timeoutSec') {
                    <input
                      type="number"
                      min="1"
                      [value]="value(sel, f)"
                      (change)="update(sel, f, $event)"
                      [disabled]="!api.canEdit()"
                    />
                  }
                  @case ('op') {
                    <select (change)="update(sel, f, $event)" [disabled]="!api.canEdit()">
                      <option value="" [selected]="!value(sel, f)" disabled>(not set)</option>
                      @for (o of transformOps; track o) {
                        <option [value]="o" [selected]="o === value(sel, f)">{{ o }}</option>
                      }
                    </select>
                  }
                  @case ('authSecret') {
                    <select (change)="update(sel, f, $event)" [disabled]="!api.canEdit()">
                      <option value="" [selected]="!value(sel, f)">(none)</option>
                      @if (unknownSecret(sel, f); as name) {
                        <option [value]="name" selected>{{ name }}</option>
                      }
                      @for (s of secrets(); track s.name) {
                        <option [value]="s.name" [selected]="s.name === value(sel, f)">
                          {{ s.name }} ({{ s.host }})
                        </option>
                      }
                    </select>
                  }
                  @default {
                    <input
                      [placeholder]="placeholders[f] ?? ''"
                      [value]="value(sel, f)"
                      (change)="update(sel, f, $event)"
                      [disabled]="!api.canEdit()"
                    />
                  }
                }
              </label>
            }
          }
          @if (sel.def.type === 'switch') {
            <p class="hint">
              Branches in evaluation order: the first true condition wins, else the default. Select
              an arrow to edit its condition, order or default.
            </p>
            <ol class="branch-list">
              @for (b of branchesOf(sel); track b.id) {
                <li>
                  {{ b.name || b.id }}:
                  <code>{{ b.isDefault ? 'default' : b.condition || '(no condition)' }}</code>
                </li>
              } @empty {
                <li class="empty">No outgoing flows yet.</li>
              }
            </ol>
            @if (sel.io.in.length) {
              <p class="hint">
                The conditions read the data keys
                @for (i of sel.io.in; track i.name) {
                  <code>{{ i.name }}</code>
                }
              </p>
            }
          } @else if (sel.def.type === 'webhook_start') {
            <p class="hint">
              A POST to the process's webhook URL starts a run and fills these outputs. Create the URL
              and turn it on in Process settings → Webhook.
            </p>
          }
          @if (hasParams(sel.def)) {
            <details #values class="settings-card">
              <summary class="settings-card-title">Values and advanced</summary>
              <p class="hint io-hint">Fixed texts, calculations, and adding inputs and outputs.</p>
              <app-io-panel
                [def]="sel.def"
                [io]="sel.io"
                [keys]="dataKeys()"
                [suggestIn]="callee().params"
                [suggestOut]="callee().returns"
                [disabled]="!api.canEdit()"
                (changed)="writeIo(sel, $event)"
              />
            </details>
          }
        } @else if (flowSel(); as fs) {
          <h3>Switch branch <app-help-link type="switch" title="Switch branch" /></h3>
          <label class="check">
            <input
              type="checkbox"
              [checked]="fs.branch.isDefault"
              (change)="setDefault(fs, $event)"
              [disabled]="!api.canEdit()"
            />
            Default branch (taken when no condition is true; has no condition)
          </label>
          <label>
            Condition (e.g. {{ '\${priority}' }} == high)
            <input
              [value]="fs.branch.condition"
              (change)="setCondition(fs, $event)"
              [disabled]="!api.canEdit() || fs.branch.isDefault"
            />
          </label>
          <label>
            Order (lower is checked first; equal: drawing order)
            <input
              type="number"
              step="1"
              placeholder="0"
              [value]="fs.branch.order"
              (change)="setOrder(fs, $event)"
              [disabled]="!api.canEdit() || fs.branch.isDefault"
            />
          </label>
        } @else if (processSel(); as ps) {
          <h3>Process settings <app-help-link title="Process settings" /></h3>
          @for (section of settings; track section.title) {
            <details class="settings-card" [open]="hasValue(ps, section.fields)">
              <summary class="settings-card-title">{{ section.title }}</summary>
              @if (section.hint) {
                <p class="hint io-hint">{{ section.hint }}</p>
              }
              @for (f of section.fields; track $index) {
                @if (f.checkbox) {
                  <label class="check">
                    <input
                      type="checkbox"
                      [checked]="checked(ps, f)"
                      (change)="toggle(ps, f, $event)"
                      [disabled]="!api.canEdit()"
                    />
                    {{ f.label }}
                  </label>
                } @else if (!f.provider || f.provider === provider(ps, section)) {
                  <label>
                    {{ f.label }}
                    @if (f.options) {
                      <select (change)="update(ps, f.name, $event)" [disabled]="!api.canEdit()">
                        <option value="" [selected]="!value(ps, f.name)">
                          (default: {{ globalOf(ps, section, f) || f.options[0] }})
                        </option>
                        @for (o of f.options; track o) {
                          <option [value]="o" [selected]="o === value(ps, f.name)">{{ o }}</option>
                        }
                      </select>
                    } @else if (f.secret) {
                      @let choices = secretChoices(f, secrets());
                      <select (change)="update(ps, f.name, $event)" [disabled]="!api.canEdit()">
                        <option value="" [selected]="!value(ps, f.name)">
                          @if (globalOf(ps, section, f); as name) {
                            (default: {{ name }})
                          } @else {
                            (none)
                          }
                        </option>
                        @if (unknownSecret(ps, f.name, choices); as name) {
                          <option [value]="name" selected>{{ name }}</option>
                        }
                        @for (s of choices; track s.name) {
                          <option [value]="s.name" [selected]="s.name === value(ps, f.name)">
                            {{ s.name }} ({{ s.host }})
                          </option>
                        }
                      </select>
                      @if (f.secretHost && !choices.length && api.canEdit()) {
                        <span class="hint">
                          Add a secret with host {{ f.secretHost }} on the Secrets page.
                        </span>
                      }
                    } @else {
                      <input
                        [type]="f.number ? 'number' : 'text'"
                        [placeholder]="placeholder(ps, section, f)"
                        [value]="value(ps, f.name)"
                        (change)="update(ps, f.name, $event)"
                        [disabled]="!api.canEdit()"
                      />
                    }
                  </label>
                }
              }
              @if (section.webhook) {
                <app-webhook-panel
                  [processId]="id()"
                  [(hasWebhook)]="hasWebhook"
                  [(url)]="hookUrl"
                  [(busy)]="busy"
                  (failed)="error.set($event)"
                  (notice)="message.set($event)"
                />
              }
            </details>
          }
        } @else if (commentSel()) {
          <h3>Comment <app-help-link type="comment" title="Comment" /></h3>
          <p class="empty">
            Double-click the comment to edit its text. The engine ignores comments.
          </p>
        } @else {
          <p class="empty">Select an element to edit its settings.</p>
        }
      </aside>
    </div>
  `,
})
export class Editor implements AfterViewInit, OnDestroy {
  protected api = inject(Api);
  private router = inject(Router);
  /** Route param; "new" means not saved yet. */
  readonly id = input.required<string>();
  private canvas = viewChild.required<ElementRef<HTMLElement>>('canvas');
  private history = viewChild(HistoryPanel);
  private values = viewChild<ElementRef<HTMLDetailsElement>>('values');
  private modeler?: Modeler;
  private savedId = '';

  protected placeholders = PLACEHOLDERS;
  protected transformOps = Object.keys(TRANSFORM_ARGS);
  protected hasParams = hasParams;
  protected secretChoices = secretChoices;
  protected settings = PROCESS_SETTINGS;
  protected legend = Object.values(STYLES);
  name = signal('');
  tab = signal<'props' | 'data' | 'log' | 'history'>('props');
  selected = signal<Selection | null>(null);
  /** A selected sequence flow that leaves a switch. */
  flowSel = signal<FlowSelection | null>(null);
  /** The root process while nothing (or the canvas itself) is selected: the panel shows its settings. */
  processSel = signal<Target | null>(null);
  /** A selected comment (bpmn:TextAnnotation): it has no settings, the panel only says how to edit it. */
  commentSel = signal(false);
  /** Choices for the secret selects (name and host only). */
  secrets = signal<SecretInfo[]>([]);
  /** The global settings, shown as the defaults of empty process settings. */
  globals = signal<Settings>({});
  /** Targets for call_process. */
  processes = signal<ProcessSummary[]>([]);
  /** This process's data, shown on the canvas; null until loaded or saved on the Data tab. */
  data = signal<Data | null>(null);
  /** The declared parameters and return values of the process the selected call runs, offered as names. */
  callee = signal<Contract>({ params: [], returns: [] });
  /** The process id callee is loaded (or loading) for. */
  private calleeId = '';
  /** Whether the mapping dialog of the selected element is open. */
  mapping = signal(false);
  /** Whether the data-flow lines are shown on the canvas. */
  dataFlow = signal(true);
  /** Its keys, offered in the parameter mapping. */
  dataKeys = computed(() => Object.keys(this.data() ?? {}).sort((a, b) => a.localeCompare(b)));
  busy = signal(false);
  /** Save stays off until the diagram is imported, so a failed load cannot overwrite the stored XML. */
  loaded = signal(false);
  message = signal('');
  error = signal('');
  /** The version shown read-only on the canvas instead of the working copy. */
  viewing = signal<ProcessVersion | null>(null);
  /** The working copy (name and XML, unsaved edits included) while a version is viewed. */
  private working: { name: string; xml: string } | null = null;
  /** Set by "Restore this version": the next save stores the note "restored from version N". */
  private restoredFrom = 0;
  /** Whether the saved process has a webhook URL. */
  hasWebhook = signal(false);
  /** The webhook URL just created, until the page is left: the server cannot show it again. */
  hookUrl = signal('');

  async ngAfterViewInit() {
    const runner: RunnerConfig = {
      allowScript: this.api.isAdmin(),
      mapData: (element: Element) => this.mapData(element),
    };
    this.modeler = new Modeler({
      container: this.canvas().nativeElement,
      additionalModules: [gridLinesModule, runnerModule, runnerRendererModule, ioBadgesModule],
      moddleExtensions: { runner: runnerModdle },
      runner,
    });
    this.modeler.on('selection.changed', (e: { newSelection: Element[] }) =>
      this.select(e.newSelection),
    );
    // Keeps the panel in sync after undo/redo or edits made elsewhere.
    this.modeler.on('element.changed', (e: { element: Element }) => {
      const shown = [this.selected(), this.flowSel(), this.processSel()].map((t) => t?.element);
      if (shown.includes(e.element)) {
        this.select([e.element]);
      }
    });

    this.api.processes().subscribe({
      next: (list) => this.processes.set(list),
      error: (e) => this.error.set('Could not load the process list: ' + errorText(e)),
    });
    // GET /api/secrets and /api/settings are for editors and admins; viewers only see what the process stores.
    if (this.api.canEdit()) {
      this.api.secrets().subscribe({
        next: (list) => this.secrets.set(list),
        error: (e) => this.error.set('Could not load the secrets: ' + errorText(e)),
      });
      this.api.settings().subscribe({
        next: (s) => this.globals.set(s),
        error: (e) => this.error.set('Could not load the global settings: ' + errorText(e)),
      });
    }
    try {
      let xml = NEW_DIAGRAM;
      if (this.id() !== 'new') {
        const p = await firstValueFrom(this.api.process(this.id()));
        this.savedId = p.id;
        this.name.set(p.name);
        this.hasWebhook.set(p.hasWebhook);
        xml = p.xml;
      }
      await this.importDiagram(xml);
      this.loadData();
      this.loaded.set(true);
    } catch (e) {
      this.error.set('Could not load the process: ' + errorText(e));
    }
  }

  ngOnDestroy() {
    this.modeler?.destroy();
  }

  /** Shows xml on the canvas, with the old runner attributes converted, and the process settings in the panel. */
  private async importDiagram(xml: string) {
    await this.modeler!.importXML(xml);
    convertLegacy(
      this.modeler!.get<Moddle>('moddle'),
      this.modeler!.get<{ getAll(): Element[] }>('elementRegistry')
        .getAll()
        .map((e) => e.businessObject as ModdleElement),
    );
    // The conversion is no command, so the badges and lines are drawn once it is done.
    this.dataFlowView().refresh();
    this.select([]);
  }

  /** Read-only while a version is viewed: no keyboard shortcuts; the CSS of .read-only blocks the mouse. */
  private setReadOnly(on: boolean) {
    const keyboard = this.modeler!.get<{ bind(): void; unbind(): void }>('keyboard');
    if (on) keyboard.unbind();
    else keyboard.bind();
  }

  /** Shows version v read-only. The first view keeps the working copy, so "Back to current" can put it back. */
  protected async view(v: ProcessVersion) {
    this.error.set('');
    this.busy.set(true);
    try {
      const full = await firstValueFrom(this.api.version(this.savedId, v.version));
      if (!this.working) {
        const { xml = '' } = await this.modeler!.saveXML({ format: true });
        this.working = { name: this.name(), xml };
      }
      // Set before the import, so Save stays off even when the import fails.
      this.viewing.set(full);
      this.setReadOnly(true);
      this.name.set(full.name);
      await this.importDiagram(full.xml ?? '');
    } catch (e) {
      this.error.set(`Could not show version ${v.version}: ` + errorText(e));
    } finally {
      this.busy.set(false);
    }
  }

  /** Puts the working copy back on the canvas. */
  protected async back() {
    if (!this.working) return;
    await this.leaveVersion(this.working);
  }

  /** Makes the viewed version the working copy; the next save stores it as a new version. */
  protected async restore() {
    const v = this.viewing();
    if (!v) return;
    // Imported again, so the working copy is the stored version even if the canvas was changed somehow.
    if (await this.leaveVersion({ name: v.name, xml: v.xml ?? '' })) {
      this.restoredFrom = v.version;
      this.message.set(`Version ${v.version} restored; save to keep it.`);
    }
  }

  /** Ends viewing with name and xml as the working copy; on an import error it stays in viewing. */
  private async leaveVersion(copy: { name: string; xml: string }): Promise<boolean> {
    this.error.set('');
    this.busy.set(true);
    try {
      await this.importDiagram(copy.xml);
      this.name.set(copy.name);
      this.working = null;
      this.viewing.set(null);
      this.setReadOnly(false);
      return true;
    } catch (e) {
      this.error.set('Could not load the diagram: ' + errorText(e));
      return false;
    } finally {
      this.busy.set(false);
    }
  }

  /** Opens the Properties tab with fresh data: it may have been edited on the Data tab. */
  protected showProps() {
    this.tab.set('props');
    this.loadData();
  }

  private loadData() {
    if (this.id() === 'new') return;
    this.api.processData(this.id()).subscribe({
      next: (d) => this.data.set(d),
      error: (e) => this.error.set('Could not load the process data: ' + errorText(e)),
    });
  }

  private dataFlowView() {
    return this.modeler!.get<{ refresh(): void; showLines(on: boolean): void }>('runnerDataFlow');
  }

  protected toggleDataFlow() {
    this.dataFlow.update((on) => !on);
    this.dataFlowView().showLines(this.dataFlow());
  }

  /** Opens the mapping of element from the canvas: selected, on the Properties tab (with fresh data keys). */
  private mapData(element: Element) {
    if (this.viewing()) return; // the canvas is read-only then, and the Properties tab off
    this.showProps();
    this.modeler!.get<{ select(e: Element): void }>('selection').select(element);
    this.mapping.set(true);
  }

  /** "Fixed text…" in the mapper: opens Values and advanced, where the text is typed. */
  protected showValues() {
    const details = this.values()?.nativeElement;
    if (details) details.open = true;
  }

  private select(elements: Element[]) {
    const def = elements.length === 1 ? runnerTypeOf(elements[0].businessObject) : undefined;
    // No mapper is shown without a runner element, so the next one must not open by itself.
    if (!def) this.mapping.set(false);
    const bo = elements[0]?.businessObject as ModdleElement;
    // A switch has no io: its mapper shows the keys its branch conditions read, read-only.
    const io = () =>
      def?.type === 'switch'
        ? { in: dataUse(bo).reads.map((k) => ({ name: k, source: 'data', value: k })), out: [] }
        : (readIo(bo) ?? { in: [], out: [] });
    this.selected.set(def ? { element: elements[0], def, io: io() } : null);
    if (def?.type === 'call_process' || def?.type === 'for_each')
      this.loadCallee(bo.get('runner:process') ?? '');
    // A flow is also selected through its label.
    const flow =
      elements.length === 1 ? ((elements[0] as Label).labelTarget ?? elements[0]) : undefined;
    const gateway = flow && switchOf(flow.businessObject);
    const branch = gateway && branches(gateway).find((b) => b.flow === flow.businessObject);
    const source = (flow as Connection | undefined)?.source as Element;
    this.flowSel.set(branch ? { element: flow as Element, gateway: source, branch } : null);
    const root = this.modeler!.get<{ getRootElement(): Element }>('canvas').getRootElement();
    const showSettings = elements.length === 0 || (elements.length === 1 && elements[0] === root);
    this.processSel.set(showSettings ? { element: root } : null);
    this.commentSel.set(elements.length === 1 && elements[0].type === 'bpmn:TextAnnotation');
  }

  /** Loads the contract of the called process id once per id; a late answer for an earlier id is dropped. */
  private loadCallee(id: string) {
    if (id === this.calleeId) return;
    this.calleeId = id;
    this.callee.set({ params: [], returns: [] });
    if (!id) return;
    this.api.process(id).subscribe({
      next: (p) => {
        if (this.calleeId === id) this.callee.set(contractOf(p.xml));
      },
      error: (e) => {
        if (this.calleeId !== id) return;
        this.calleeId = ''; // the next selection tries again
        this.error.set('Could not load the called process: ' + errorText(e));
      },
    });
  }

  /** A settings card starts open when any of its fields is set. */
  protected hasValue(sel: Target, fields: SettingField[]): boolean {
    return fields.some((f) => this.value(sel, f.name) !== '');
  }

  /** The label of an element setting; '' hides it (a transform arg its op does not use). */
  protected fieldLabel(sel: Selection, field: string): string {
    if (sel.def.type !== 'transform' || (field !== 'arg' && field !== 'arg2')) return LABELS[field];
    return TRANSFORM_ARGS[this.value(sel, 'op')]?.[field === 'arg' ? 0 : 1] ?? '';
  }

  protected value(sel: Target, field: string): string {
    return sel.element.businessObject.get('runner:' + field) ?? '';
  }

  /** The global setting an empty field falls back to, or '' (see globalDefault). */
  protected globalOf(ps: Target, section: SettingSection, f: SettingField): string {
    return globalDefault(section, f.name, this.globals(), (name) => this.value(ps, name));
  }

  protected placeholder(ps: Target, section: SettingSection, f: SettingField): string {
    const global = this.globalOf(ps, section, f);
    return global ? 'default: ' + global : (f.placeholder ?? '');
  }

  /** The AI provider in effect, which decides the AI fields shown; section is the AI section. */
  protected provider(ps: Target, section: SettingSection): string {
    const f = { name: 'aiProvider', label: '' };
    return this.value(ps, 'aiProvider') || this.globalOf(ps, section, f) || 'claude';
  }

  /** The stored secret name when it is not among choices (deleted, other host, or the list is not loaded), so the select still shows it. */
  protected unknownSecret(ps: Target, field: string, choices = this.secrets()): string {
    const name = this.value(ps, field);
    return name && !choices.some((s) => s.name === name) ? name : '';
  }

  protected update(sel: Target, field: string, event: Event) {
    const raw = (event.target as HTMLInputElement).value;
    // A prefix such as "token " keeps its trailing space.
    const value = field === 'authPrefix' ? raw : raw.trim();
    // An empty field removes the attribute instead of writing runner:x="".
    this.modeling().updateProperties(sel.element, { ['runner:' + field]: value || undefined });
  }

  protected checked(sel: Target, f: SettingField): boolean {
    const v = this.value(sel, f.name);
    return f.checkbox === 'on' ? v !== 'false' : v === 'true';
  }

  protected toggle(sel: Target, f: SettingField, event: Event) {
    const on = (event.target as HTMLInputElement).checked;
    const value = on === (f.checkbox === 'on') ? undefined : String(on);
    this.modeling().updateProperties(sel.element, { ['runner:' + f.name]: value });
  }

  private modeling() {
    return this.modeler!.get<{
      updateProperties(el: Element, props: object): void;
      updateModdleProperties(el: Element, target: ModdleElement, props: object): void;
    }>('modeling');
  }

  protected branchesOf(sel: Target): Branch[] {
    return branches(sel.element.businessObject as ModdleElement);
  }

  protected setCondition(fs: FlowSelection, event: Event) {
    const condition = (event.target as HTMLInputElement).value.trim();
    this.modeling().updateProperties(fs.element, conditionProps(fs.branch, condition));
  }

  protected setOrder(fs: FlowSelection, event: Event) {
    const order = (event.target as HTMLInputElement).value.trim();
    this.modeling().updateProperties(fs.element, { 'runner:order': order || undefined });
  }

  /** Makes the flow the gateway's default (which unsets the previous one) without a condition, or unsets it. */
  protected setDefault(fs: FlowSelection, event: Event) {
    const on = (event.target as HTMLInputElement).checked;
    if (on) this.modeling().updateProperties(fs.element, conditionProps(fs.branch, ''));
    this.modeling().updateProperties(fs.gateway, {
      default: on ? fs.element.businessObject : undefined,
    });
  }

  /** The timer start's schedule: the body of its timeCycle. */
  protected schedule(sel: Target): string {
    const timer = timerDefinition(sel.element.businessObject as ModdleElement);
    return timer?.get('timeCycle')?.get('body') ?? '';
  }

  protected setSchedule(sel: Target, event: Event) {
    const body = (event.target as HTMLInputElement).value.trim();
    const timer = timerDefinition(sel.element.businessObject as ModdleElement);
    if (!timer) return;
    const expr = body
      ? this.modeler!.get<Moddle>('moddle').create('bpmn:FormalExpression', { body })
      : undefined;
    if (expr) expr.$parent = timer;
    this.modeling().updateModdleProperties(sel.element, timer, { timeCycle: expr });
  }

  /** Replaces the element's runner:io through modeling, so the edit can be undone. */
  protected writeIo(sel: Selection, io: Io) {
    const moddle = this.modeler!.get<Moddle>('moddle');
    const modeling = this.modeling();
    const el = createIo(moddle, io);
    const ext = (sel.element.businessObject as ModdleElement).extensionElements;
    if (ext) {
      el.$parent = ext;
      const others = (ext.get('values') as ModdleElement[]).filter((v) => v.$type !== 'runner:Io');
      modeling.updateModdleProperties(sel.element, ext, { values: [...others, el] });
    } else {
      const created = moddle.create('bpmn:ExtensionElements', { values: [el] });
      created.$parent = sel.element.businessObject;
      el.$parent = created;
      modeling.updateProperties(sel.element, { extensionElements: created });
    }
  }

  /** Sets the called process and shows its name as the element's label. */
  protected chooseProcess(sel: Selection, event: Event) {
    const id = (event.target as HTMLSelectElement).value;
    const callee = this.processes().find((p) => p.id === id)?.name;
    const name = callee && sel.def.type === 'for_each' ? 'for each: ' + callee : callee;
    this.modeling().updateProperties(sel.element, { 'runner:process': id, name });
  }

  /** Saves the diagram; creates the process on the first save. Returns the process id, or null on failure. */
  private async persist(): Promise<string | null> {
    const name = this.name().trim();
    if (!name) {
      this.error.set('Enter a process name.');
      return null;
    }
    this.error.set('');
    this.busy.set(true);
    try {
      const { xml = '' } = await this.modeler!.saveXML({ format: true });
      if (this.savedId) {
        const note = this.restoredFrom ? `restored from version ${this.restoredFrom}` : '';
        await firstValueFrom(this.api.saveProcess(this.savedId, name, xml, note));
        this.restoredFrom = 0;
      } else {
        this.savedId = (await firstValueFrom(this.api.createProcess(name, xml))).id;
        // Same route, so the component (and modeler) is kept.
        this.router.navigate(['/processes', this.savedId], { replaceUrl: true });
      }
      this.message.set('Saved at ' + new Date().toLocaleTimeString());
      this.history()?.load();
      return this.savedId;
    } catch (e) {
      this.error.set(errorText(e));
      return null;
    } finally {
      this.busy.set(false);
    }
  }

  save() {
    this.persist();
  }

  async run() {
    const id = await this.persist();
    if (!id) return;
    this.busy.set(true);
    try {
      const run = await firstValueFrom(this.api.runProcess(id));
      this.router.navigate(['/runs', run.id]);
    } catch (e) {
      this.error.set(errorText(e));
    } finally {
      this.busy.set(false);
    }
  }
}
