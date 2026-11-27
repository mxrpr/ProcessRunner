import {
  AfterViewInit,
  Component,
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
import type { Element } from 'bpmn-js/lib/model/Types';
import { firstValueFrom } from 'rxjs';
// The old runner:script and runner:from are deliberately not declared there: their local names clash with
// bpmn:ScriptTask#script and bpmn:Assignment#from, which moddle rejects. Undeclared namespaced attributes
// live in $attrs, where the conversion on load reads them.
import runnerModdle from '../../assets/runner-moddle.json';
import { Api, errorText, ProcessSummary, SecretInfo } from '../api';
import { gridLinesModule } from './grid-lines';
import { IoPanel } from './io-panel';
import { ProcessData } from './process-data';
import { ProcessLog } from './process-log';
import { convertLegacy, createIo, Io, Moddle, ModdleElement, readIo } from './runner-io';
import { RunnerConfig, runnerModule } from './runner-module';
import { hasParams, NEW_DIAGRAM, RunnerTypeDef, runnerTypeOf } from './runner-types';

const LABELS: Record<string, string> = {
  shell: 'Shell',
  timeoutSec: 'Timeout (seconds)',
  process: 'Process to call',
  pollSec: 'Poll every (seconds, min 2)',
  authSecret: 'Auth secret (optional)',
  authHeader: 'Auth header',
  authPrefix: 'Auth value prefix',
  op: 'Operation',
};

const PLACEHOLDERS: Record<string, string> = {
  authHeader: 'Authorization',
  authPrefix: '"Bearer " for Authorization, else none',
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

interface SettingField {
  name: string;
  label: string;
  /** A select; the first option is the backend's default. */
  options?: string[];
  /** A select of the secrets from GET /api/secrets. */
  secret?: boolean;
  /** A checkbox that is on by default: off writes "false", on removes the attribute. */
  checkbox?: boolean;
  number?: boolean;
  placeholder?: string;
  /** Shown only for this AI provider. */
  provider?: 'claude' | 'openai';
}

/** Runner attributes of the root bpmn:process, read by the backend (see README "Process settings"). */
const SETTINGS: { title: string; fields: SettingField[] }[] = [
  {
    title: 'SMTP (send_mail; no host = server config)',
    fields: [
      { name: 'smtpHost', label: 'Host' },
      { name: 'smtpPort', label: 'Port', number: true, placeholder: '587 / 465 / 25 by TLS' },
      { name: 'smtpTLS', label: 'TLS', options: ['starttls', 'tls', 'none'] },
      { name: 'smtpUser', label: 'User' },
      { name: 'smtpSecret', label: 'Password', secret: true },
      { name: 'smtpFrom', label: 'From address' },
    ],
  },
  {
    title: 'IMAP (receive_mail)',
    fields: [
      { name: 'imapHost', label: 'Host' },
      { name: 'imapPort', label: 'Port', number: true, placeholder: '993 / 143 by TLS' },
      { name: 'imapTLS', label: 'TLS', options: ['tls', 'starttls', 'none'] },
      { name: 'imapUser', label: 'User' },
      { name: 'imapSecret', label: 'Password', secret: true },
    ],
  },
  {
    title: 'AI (ai_prompt)',
    fields: [
      { name: 'aiProvider', label: 'Provider', options: ['claude', 'openai'] },
      { name: 'aiModel', label: 'Model', placeholder: 'claude-opus-5-5', provider: 'claude' },
      { name: 'aiModel', label: 'Model', placeholder: 'e.g. llama3', provider: 'openai' },
      {
        name: 'aiBaseURL',
        label: 'Base URL',
        placeholder: 'http://localhost:11434/v1',
        provider: 'openai',
      },
      { name: 'aiSecret', label: 'API key (optional for local models)', secret: true },
      {
        name: 'aiFallback',
        label: 'Server-side refusal fallback',
        options: ['true', 'false'],
        provider: 'claude',
      },
    ],
  },
  {
    title: 'Logging',
    fields: [
      { name: 'logEnabled', label: 'Enable process log', checkbox: true },
      { name: 'logLevel', label: 'Level', options: ['info', 'debug', 'warn', 'error'] },
    ],
  },
];

/** The element whose runner:* attributes the panel edits. */
interface Target {
  element: Element;
}

interface Selection extends Target {
  def: RunnerTypeDef;
  /** Its parameter mapping; read once per selection or change, so the panel gets a stable object. */
  io: Io;
}

@Component({
  selector: 'app-editor',
  imports: [FormsModule, RouterLink, ProcessData, ProcessLog, IoPanel],
  template: `
    <div class="toolbar">
      <input
        class="name-input"
        [(ngModel)]="name"
        placeholder="Process name"
        aria-label="Process name"
        [disabled]="!api.canEdit()"
      />
      @if (api.canEdit()) {
        <button class="btn btn-secondary" (click)="save()" [disabled]="busy() || !loaded()">
          Save
        </button>
        <button class="btn btn-primary" (click)="run()" [disabled]="busy() || !loaded()">
          Save and run
        </button>
      }
      @if (id() !== 'new') {
        <a class="btn btn-ghost" [routerLink]="['/processes', id(), 'runs']">Runs</a>
      }
      <span class="msg" aria-live="polite">{{ message() }}</span>
      @if (error()) {
        <span class="error" role="alert">{{ error() }}</span>
      }
    </div>
    <div class="editor">
      <div #canvas class="canvas"></div>
      <aside class="panel" [class.wide]="tab() === 'log'">
        <div class="tabs" role="tablist">
          <button role="tab" [attr.aria-selected]="tab() === 'props'" (click)="showProps()">
            Properties
          </button>
          <button role="tab" [attr.aria-selected]="tab() === 'data'" (click)="tab.set('data')">
            Data
          </button>
          <button role="tab" [attr.aria-selected]="tab() === 'log'" (click)="tab.set('log')">
            Log
          </button>
        </div>
        @if (tab() === 'data' || tab() === 'log') {
          @if (id() === 'new') {
            <p class="empty">Save the process first.</p>
          } @else if (tab() === 'data') {
            <app-process-data [processId]="id()" />
          } @else {
            <app-process-log [processId]="id()" />
          }
        } @else if (selected(); as sel) {
          <h3>{{ sel.def.title }}</h3>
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
          @if (hasParams(sel.def)) {
            <app-io-panel
              [def]="sel.def"
              [io]="sel.io"
              [keys]="dataKeys()"
              [disabled]="!api.canEdit()"
              (changed)="writeIo(sel, $event)"
            />
          } @else if (!sel.def.fields.length) {
            <p class="empty">No settings.</p>
          }
        } @else if (processSel(); as ps) {
          <h3>Process settings</h3>
          @for (section of settings; track section.title) {
            <details class="settings-card" [open]="hasValue(ps, section.fields)">
              <summary class="settings-card-title">{{ section.title }}</summary>
              @for (f of section.fields; track $index) {
                @if (f.checkbox) {
                  <label class="check">
                    <input
                      type="checkbox"
                      [checked]="value(ps, f.name) !== 'false'"
                      (change)="toggle(ps, f.name, $event)"
                      [disabled]="!api.canEdit()"
                    />
                    {{ f.label }}
                  </label>
                } @else if (!f.provider || f.provider === provider(ps)) {
                  <label>
                    {{ f.label }}
                    @if (f.options) {
                      <select (change)="update(ps, f.name, $event)" [disabled]="!api.canEdit()">
                        <option value="" [selected]="!value(ps, f.name)">
                          (default: {{ f.options[0] }})
                        </option>
                        @for (o of f.options; track o) {
                          <option [value]="o" [selected]="o === value(ps, f.name)">{{ o }}</option>
                        }
                      </select>
                    } @else if (f.secret) {
                      <select (change)="update(ps, f.name, $event)" [disabled]="!api.canEdit()">
                        <option value="" [selected]="!value(ps, f.name)">(none)</option>
                        @if (unknownSecret(ps, f.name); as name) {
                          <option [value]="name" selected>{{ name }}</option>
                        }
                        @for (s of secrets(); track s.name) {
                          <option [value]="s.name" [selected]="s.name === value(ps, f.name)">
                            {{ s.name }} ({{ s.host }})
                          </option>
                        }
                      </select>
                    } @else {
                      <input
                        [type]="f.number ? 'number' : 'text'"
                        [placeholder]="f.placeholder ?? ''"
                        [value]="value(ps, f.name)"
                        (change)="update(ps, f.name, $event)"
                        [disabled]="!api.canEdit()"
                      />
                    }
                  </label>
                }
              }
            </details>
          }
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
  private modeler?: Modeler;
  private savedId = '';

  protected placeholders = PLACEHOLDERS;
  protected transformOps = Object.keys(TRANSFORM_ARGS);
  protected hasParams = hasParams;
  protected settings = SETTINGS;
  name = signal('');
  tab = signal<'props' | 'data' | 'log'>('props');
  selected = signal<Selection | null>(null);
  /** The root process while nothing (or the canvas itself) is selected: the panel shows its settings. */
  processSel = signal<Target | null>(null);
  /** Choices for the secret selects (name and host only). */
  secrets = signal<SecretInfo[]>([]);
  /** Targets for call_process. */
  processes = signal<ProcessSummary[]>([]);
  /** Keys of this process's data, offered in the parameter mapping. */
  dataKeys = signal<string[]>([]);
  busy = signal(false);
  /** Save stays off until the diagram is imported, so a failed load cannot overwrite the stored XML. */
  loaded = signal(false);
  message = signal('');
  error = signal('');

  async ngAfterViewInit() {
    const runner: RunnerConfig = { allowScript: this.api.isAdmin() };
    this.modeler = new Modeler({
      container: this.canvas().nativeElement,
      additionalModules: [gridLinesModule, runnerModule],
      moddleExtensions: { runner: runnerModdle },
      runner,
    });
    this.modeler.on('selection.changed', (e: { newSelection: Element[] }) =>
      this.select(e.newSelection),
    );
    // Keeps the panel in sync after undo/redo or edits made elsewhere.
    this.modeler.on('element.changed', (e: { element: Element }) => {
      if (e.element === this.selected()?.element || e.element === this.processSel()?.element) {
        this.select([e.element]);
      }
    });

    this.api.processes().subscribe({
      next: (list) => this.processes.set(list),
      error: (e) => this.error.set('Could not load the process list: ' + errorText(e)),
    });
    // GET /api/secrets is for editors and admins; viewers only see the stored names.
    if (this.api.canEdit()) {
      this.api.secrets().subscribe({
        next: (list) => this.secrets.set(list),
        error: (e) => this.error.set('Could not load the secrets: ' + errorText(e)),
      });
    }
    try {
      let xml = NEW_DIAGRAM;
      if (this.id() !== 'new') {
        const p = await firstValueFrom(this.api.process(this.id()));
        this.savedId = p.id;
        this.name.set(p.name);
        xml = p.xml;
      }
      await this.modeler.importXML(xml);
      convertLegacy(
        this.modeler.get<Moddle>('moddle'),
        this.modeler
          .get<{ getAll(): Element[] }>('elementRegistry')
          .getAll()
          .map((e) => e.businessObject as ModdleElement),
      );
      this.loadKeys();
      this.loaded.set(true);
      this.select([]);
    } catch (e) {
      this.error.set('Could not load the process: ' + errorText(e));
    }
  }

  ngOnDestroy() {
    this.modeler?.destroy();
  }

  /** Opens the Properties tab with fresh data keys: they may have been edited on the Data tab. */
  protected showProps() {
    this.tab.set('props');
    this.loadKeys();
  }

  private loadKeys() {
    if (this.id() === 'new') return;
    this.api.processData(this.id()).subscribe({
      next: (d) => this.dataKeys.set(Object.keys(d).sort()),
      error: (e) => this.error.set('Could not load the data keys: ' + errorText(e)),
    });
  }

  private select(elements: Element[]) {
    const def = elements.length === 1 ? runnerTypeOf(elements[0].businessObject) : undefined;
    const io = () => readIo(elements[0].businessObject) ?? { in: [], out: [] };
    this.selected.set(def ? { element: elements[0], def, io: io() } : null);
    const root = this.modeler!.get<{ getRootElement(): Element }>('canvas').getRootElement();
    const showSettings = elements.length === 0 || (elements.length === 1 && elements[0] === root);
    this.processSel.set(showSettings ? { element: root } : null);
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

  protected provider(ps: Target): string {
    return this.value(ps, 'aiProvider') || 'claude';
  }

  /** The stored secret name when it is not in the list (deleted, or the list is not loaded), so the select still shows it. */
  protected unknownSecret(ps: Target, field: string): string {
    const name = this.value(ps, field);
    return name && !this.secrets().some((s) => s.name === name) ? name : '';
  }

  protected update(sel: Target, field: string, event: Event) {
    const raw = (event.target as HTMLInputElement).value;
    // A prefix such as "token " keeps its trailing space.
    const value = field === 'authPrefix' ? raw : raw.trim();
    // An empty field removes the attribute instead of writing runner:x="".
    this.modeler!.get<{ updateProperties(el: Element, props: object): void }>(
      'modeling',
    ).updateProperties(sel.element, { ['runner:' + field]: value || undefined });
  }

  protected toggle(sel: Target, field: string, event: Event) {
    const on = (event.target as HTMLInputElement).checked;
    this.modeler!.get<{ updateProperties(el: Element, props: object): void }>(
      'modeling',
    ).updateProperties(sel.element, { ['runner:' + field]: on ? undefined : 'false' });
  }

  /** Replaces the element's runner:io through modeling, so the edit can be undone. */
  protected writeIo(sel: Selection, io: Io) {
    const moddle = this.modeler!.get<Moddle>('moddle');
    const modeling = this.modeler!.get<{
      updateProperties(el: Element, props: object): void;
      updateModdleProperties(el: Element, target: ModdleElement, props: object): void;
    }>('modeling');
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
    const name = this.processes().find((p) => p.id === id)?.name;
    this.modeler!.get<{ updateProperties(el: Element, props: object): void }>(
      'modeling',
    ).updateProperties(sel.element, { 'runner:process': id, name });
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
        await firstValueFrom(this.api.saveProcess(this.savedId, name, xml));
      } else {
        this.savedId = (await firstValueFrom(this.api.createProcess(name, xml))).id;
        // Same route, so the component (and modeler) is kept.
        this.router.navigate(['/processes', this.savedId], { replaceUrl: true });
      }
      this.message.set('Saved at ' + new Date().toLocaleTimeString());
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
