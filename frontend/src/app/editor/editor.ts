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
// runner:script is deliberately not declared there: its local name clashes with bpmn:ScriptTask#script,
// which moddle rejects. Undeclared namespaced attributes live in $attrs and round-trip as runner:script="...".
import runnerModdle from '../../assets/runner-moddle.json';
import { Api, errorText, ProcessSummary, SecretInfo } from '../api';
import { ProcessData } from './process-data';
import { RunnerConfig, runnerModule } from './runner-module';
import { NEW_DIAGRAM, RunnerTypeDef, runnerTypeOf } from './runner-types';

const LABELS: Record<string, string> = {
  condition: 'Condition (e.g. ${count} > 3)',
  to: 'To',
  subject: 'Subject',
  body: 'Body',
  shell: 'Shell',
  script: 'Script',
  outputVar: 'Output variable',
  timeoutSec: 'Timeout (seconds)',
  process: 'Process to call',
  inputs: 'Inputs (optional)',
  outputs: 'Outputs (optional)',
  // runner:from is not declared in the moddle file either: it clashes with bpmn:Assignment#from.
  from: 'From contains (optional)',
  pollSec: 'Poll every (seconds, min 2)',
  system: 'System prompt (optional)',
  prompt: 'Prompt',
};

/** Help text under a field. */
const HINTS: Record<string, string> = {
  inputs:
    'Comma-separated calleeKey=callerKey or key; copied into the called process before the call.',
  outputs: 'Comma-separated callerKey=calleeKey or key; copied back after the call.',
};

interface SettingField {
  name: string;
  label: string;
  /** A select; the first option is the backend's default. */
  options?: string[];
  /** A select of the secrets from GET /api/secrets. */
  secret?: boolean;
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
];

/** The element whose runner:* attributes the panel edits. */
interface Target {
  element: Element;
}

interface Selection extends Target {
  def: RunnerTypeDef;
}

@Component({
  selector: 'app-editor',
  imports: [FormsModule, RouterLink, ProcessData],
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
      <aside class="panel">
        <div class="tabs" role="tablist">
          <button role="tab" [attr.aria-selected]="tab() === 'props'" (click)="tab.set('props')">
            Properties
          </button>
          <button role="tab" [attr.aria-selected]="tab() === 'data'" (click)="tab.set('data')">
            Data
          </button>
        </div>
        @if (tab() === 'data') {
          @if (id() === 'new') {
            <p class="empty">Save the process first.</p>
          } @else {
            <app-process-data [processId]="id()" />
          }
        } @else if (selected(); as sel) {
          <h3>{{ sel.def.title }}</h3>
          @for (f of sel.def.fields; track f) {
            <label>
              {{ labels[f] }}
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
                @case ('script') {
                  <textarea
                    rows="8"
                    [value]="value(sel, f)"
                    (change)="update(sel, f, $event)"
                    [disabled]="!api.canEdit()"
                  ></textarea>
                }
                @case ('body') {
                  <textarea
                    rows="5"
                    [value]="value(sel, f)"
                    (change)="update(sel, f, $event)"
                    [disabled]="!api.canEdit()"
                  ></textarea>
                }
                @case ('system') {
                  <textarea
                    rows="3"
                    [value]="value(sel, f)"
                    (change)="update(sel, f, $event)"
                    [disabled]="!api.canEdit()"
                  ></textarea>
                }
                @case ('prompt') {
                  <textarea
                    rows="8"
                    [value]="value(sel, f)"
                    (change)="update(sel, f, $event)"
                    [disabled]="!api.canEdit()"
                  ></textarea>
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
                @default {
                  <input
                    [value]="value(sel, f)"
                    (change)="update(sel, f, $event)"
                    [disabled]="!api.canEdit()"
                  />
                }
              }
              @if (hints[f]) {
                <small class="hint">{{ hints[f] }}</small>
              }
            </label>
          } @empty {
            <p class="empty">No settings.</p>
          }
        } @else if (processSel(); as ps) {
          <h3>Process settings</h3>
          @for (section of settings; track section.title) {
            <h4 class="section-title">{{ section.title }}</h4>
            @for (f of section.fields; track $index) {
              @if (!f.provider || f.provider === provider(ps)) {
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

  protected labels = LABELS;
  protected hints = HINTS;
  protected settings = SETTINGS;
  name = signal('');
  tab = signal<'props' | 'data'>('props');
  selected = signal<Selection | null>(null);
  /** The root process while nothing (or the canvas itself) is selected: the panel shows its settings. */
  processSel = signal<Target | null>(null);
  /** Choices for the secret selects (name and host only). */
  secrets = signal<SecretInfo[]>([]);
  /** Targets for call_process. */
  processes = signal<ProcessSummary[]>([]);
  busy = signal(false);
  /** Save stays off until the diagram is imported, so a failed load cannot overwrite the stored XML. */
  loaded = signal(false);
  message = signal('');
  error = signal('');

  async ngAfterViewInit() {
    const runner: RunnerConfig = { allowScript: this.api.isAdmin() };
    this.modeler = new Modeler({
      container: this.canvas().nativeElement,
      additionalModules: [runnerModule],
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
      this.loaded.set(true);
      this.select([]);
    } catch (e) {
      this.error.set('Could not load the process: ' + errorText(e));
    }
  }

  ngOnDestroy() {
    this.modeler?.destroy();
  }

  private select(elements: Element[]) {
    const def = elements.length === 1 ? runnerTypeOf(elements[0].businessObject) : undefined;
    this.selected.set(def ? { element: elements[0], def } : null);
    const root = this.modeler!.get<{ getRootElement(): Element }>('canvas').getRootElement();
    const showSettings = elements.length === 0 || (elements.length === 1 && elements[0] === root);
    this.processSel.set(showSettings ? { element: root } : null);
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
    const value = (event.target as HTMLInputElement).value.trim();
    // An empty field removes the attribute instead of writing runner:x="".
    this.modeler!.get<{ updateProperties(el: Element, props: object): void }>(
      'modeling',
    ).updateProperties(sel.element, { ['runner:' + field]: value || undefined });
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
