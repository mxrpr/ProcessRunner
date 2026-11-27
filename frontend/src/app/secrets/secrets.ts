import { Component, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Api, errorText, SecretInfo } from '../api';

/** Admin page for secrets. Values are write-only: the API never returns them. */
@Component({
  selector: 'app-secrets',
  imports: [FormsModule],
  template: `
    <h1>Secrets</h1>
    <p class="muted">
      A secret is only sent to its host (host:port for SMTP and IMAP, the base URL for AI,
      scheme://host[:port] for HTTP requests).
    </p>
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <div class="card">
      <table class="table">
        <thead>
          <tr>
            <th>Name</th>
            <th>Host</th>
            <th><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          @for (s of secrets(); track s.name) {
            <tr>
              <td>{{ s.name }}</td>
              <td>
                <code>{{ s.host }}</code>
              </td>
              <td class="actions">
                <button class="btn btn-danger btn-sm" (click)="remove(s)">Delete</button>
              </td>
            </tr>
          } @empty {
            <tr>
              <td colspan="3" class="empty">No secrets yet.</td>
            </tr>
          }
        </tbody>
      </table>
    </div>
    <form class="card form-row" (ngSubmit)="save()">
      <h2>Add or replace</h2>
      <label class="field"
        >Name <input name="name" [(ngModel)]="name" required autocomplete="off" />
      </label>
      <label class="field"
        >Host
        <input
          name="host"
          [(ngModel)]="host"
          placeholder="smtp.example.com:587 or https://api.anthropic.com"
          required
          autocomplete="off"
        />
      </label>
      <label class="field"
        >Value
        <input
          name="value"
          type="password"
          [(ngModel)]="value"
          required
          autocomplete="new-password"
        />
      </label>
      <button class="btn btn-primary" type="submit">Save</button>
    </form>
  `,
})
export class Secrets implements OnInit {
  private api = inject(Api);
  secrets = signal<SecretInfo[]>([]);
  error = signal('');
  name = '';
  host = '';
  value = '';

  ngOnInit() {
    this.load();
  }

  load() {
    this.api.secrets().subscribe({
      next: (s) => this.secrets.set(s),
      error: (e) => this.error.set(errorText(e)),
    });
  }

  save() {
    this.error.set('');
    this.api.putSecret(this.name.trim(), this.value, this.host.trim()).subscribe({
      next: () => {
        this.name = '';
        this.host = '';
        this.value = '';
        this.load();
      },
      error: (e) => this.error.set(errorText(e)),
    });
  }

  remove(s: SecretInfo) {
    if (!confirm(`Delete secret "${s.name}"? Processes that use it will fail.`)) return;
    this.api.deleteSecret(s.name).subscribe({
      next: () => this.load(),
      error: (e) => this.error.set(errorText(e)),
    });
  }
}
