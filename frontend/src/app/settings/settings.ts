import { DatePipe } from '@angular/common';
import { Component, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Api, errorText, SecretInfo, SettingChange, Settings as SettingValues } from '../api';
import { GLOBAL_SETTINGS } from '../setting-fields';

/** Admin page for the global settings: the defaults of every process, and the server log level. */
@Component({
  selector: 'app-settings',
  imports: [DatePipe, FormsModule],
  template: `
    <h1>Settings</h1>
    <p class="muted">
      Defaults for all processes. A process that sets its own SMTP host, IMAP host or AI provider,
      base URL or API key uses its own settings for that whole group instead. Passwords and API keys
      are picked from the Secrets page.
    </p>
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <form (ngSubmit)="save()">
      @for (section of sections; track section.title) {
        <section class="card form-row" [attr.aria-label]="section.title">
          <h2>{{ section.title }}</h2>
          @for (f of section.fields; track $index) {
            @if (!f.provider || f.provider === (value('aiProvider') || 'claude')) {
              <label class="field">
                {{ f.label }}
                @if (f.options) {
                  <select [name]="f.name" (change)="set(f.name, $event)">
                    <option value="" [selected]="!value(f.name)">
                      (default: {{ f.options[0] }})
                    </option>
                    @for (o of f.options; track o) {
                      <option [value]="o" [selected]="o === value(f.name)">{{ o }}</option>
                    }
                  </select>
                } @else if (f.secret) {
                  <select [name]="f.name" (change)="set(f.name, $event)">
                    <option value="" [selected]="!value(f.name)">(none)</option>
                    @if (unknownSecret(f.name); as name) {
                      <option [value]="name" selected>{{ name }}</option>
                    }
                    @for (s of secrets(); track s.name) {
                      <option [value]="s.name" [selected]="s.name === value(f.name)">
                        {{ s.name }} ({{ s.host }})
                      </option>
                    }
                  </select>
                } @else {
                  <input
                    [name]="f.name"
                    [type]="f.number ? 'number' : 'text'"
                    [placeholder]="f.placeholder ?? ''"
                    [value]="value(f.name)"
                    (change)="set(f.name, $event)"
                    autocomplete="off"
                  />
                }
              </label>
            }
          }
        </section>
      }
      <div class="row">
        <button class="btn btn-primary" type="submit" [disabled]="busy()">Save</button>
        @if (message()) {
          <span class="muted" role="status">{{ message() }}</span>
        }
      </div>
    </form>
    <h2>History</h2>
    <div class="card">
      <table class="table">
        <thead>
          <tr>
            <th>When</th>
            <th>Who</th>
            <th>Setting</th>
            <th>Change</th>
          </tr>
        </thead>
        <tbody>
          @for (c of history(); track $index) {
            <tr>
              <td>{{ c.changedAt | date: 'medium' }}</td>
              <td>{{ c.changedBy }}</td>
              <td>{{ c.key }}</td>
              <td>
                <code>{{ c.oldValue || '(not set)' }}</code> →
                <code>{{ c.newValue || '(not set)' }}</code>
              </td>
            </tr>
          } @empty {
            <tr>
              <td colspan="4" class="empty">No changes yet.</td>
            </tr>
          }
        </tbody>
      </table>
    </div>
  `,
})
export class Settings implements OnInit {
  private api = inject(Api);
  protected sections = GLOBAL_SETTINGS;
  /** The form: setting name to value; '' and missing both mean not set. */
  values = signal<SettingValues>({});
  secrets = signal<SecretInfo[]>([]);
  history = signal<SettingChange[]>([]);
  busy = signal(false);
  error = signal('');
  message = signal('');

  ngOnInit() {
    const fail = (e: unknown) => this.error.set(errorText(e));
    this.api.settings().subscribe({ next: (s) => this.values.set(s), error: fail });
    this.api.secrets().subscribe({ next: (s) => this.secrets.set(s), error: fail });
    this.loadHistory();
  }

  private loadHistory() {
    this.api.settingsHistory().subscribe({
      next: (h) => this.history.set(h),
      error: (e) => this.error.set(errorText(e)),
    });
  }

  protected value(name: string): string {
    return this.values()[name] ?? '';
  }

  protected set(name: string, event: Event) {
    const value = (event.target as HTMLInputElement).value.trim();
    this.values.update((v) => ({ ...v, [name]: value }));
  }

  /** The stored secret name when it is not in the list (deleted), so the select still shows it. */
  protected unknownSecret(field: string): string {
    const name = this.value(field);
    return name && !this.secrets().some((s) => s.name === name) ? name : '';
  }

  save() {
    this.error.set('');
    this.message.set('');
    this.busy.set(true);
    // Only what is set is sent: the server unsets every setting that is missing.
    const set = Object.fromEntries(Object.entries(this.values()).filter(([, v]) => v !== ''));
    this.api.saveSettings(set).subscribe({
      next: (stored) => {
        this.values.set(stored);
        this.busy.set(false);
        this.message.set('Saved.');
        this.loadHistory();
      },
      error: (e) => {
        this.busy.set(false);
        this.error.set(errorText(e));
      },
    });
  }
}
