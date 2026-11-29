import { Component, inject, input, OnInit, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Api, Data, errorText } from '../api';

interface Row {
  key: string;
  value: string;
}

/** Turns table rows into the data map; returns an error text for empty or duplicate keys. */
export function rowsToData(rows: Row[]): Data | string {
  const data: Data = {};
  for (const { key, value } of rows) {
    const k = key.trim();
    if (!k) return 'Every row needs a key.';
    if (Object.hasOwn(data, k)) return `Duplicate key "${k}".`;
    data[k] = value;
  }
  return data;
}

/** Key/value data of one saved process (GET/PUT /api/processes/{id}/data). */
@Component({
  selector: 'app-process-data',
  imports: [FormsModule],
  template: `
    <p class="hint">
      Element inputs read these values (as a data key, or as
      <code>\${{ '{' }}key{{ '}' }}</code> in a text). Runs write their mapped outputs here.
    </p>
    @if (loaded()) {
      <table class="table compact">
        <thead>
          <tr>
            <th>Key</th>
            <th>Value</th>
            @if (api.canEdit()) {
              <th><span class="sr-only">Actions</span></th>
            }
          </tr>
        </thead>
        <tbody>
          @for (row of rows(); track row; let i = $index) {
            <tr>
              <td>
                <input
                  [(ngModel)]="row.key"
                  [attr.aria-label]="'Key ' + (i + 1)"
                  [disabled]="!api.canEdit()"
                />
              </td>
              <td>
                <input
                  [(ngModel)]="row.value"
                  [attr.aria-label]="'Value ' + (i + 1)"
                  [disabled]="!api.canEdit()"
                />
              </td>
              @if (api.canEdit()) {
                <td>
                  <button
                    class="btn btn-ghost btn-sm"
                    (click)="remove(row)"
                    [attr.aria-label]="'Remove row ' + (i + 1)"
                  >
                    ✕
                  </button>
                </td>
              }
            </tr>
          } @empty {
            <tr>
              <td colspan="3" class="empty">No data yet.</td>
            </tr>
          }
        </tbody>
      </table>
      @if (api.canEdit()) {
        <div class="row">
          <button class="btn btn-secondary btn-sm" (click)="add()">Add row</button>
          <button class="btn btn-primary btn-sm" (click)="save()">Save data</button>
        </div>
      }
    }
    <p class="msg" aria-live="polite">{{ message() }}</p>
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
  `,
})
export class ProcessData implements OnInit {
  protected api = inject(Api);
  readonly processId = input.required<string>();
  /** The data just stored, after each successful save. */
  readonly saved = output<Data>();
  rows = signal<Row[]>([]);
  /** The table stays hidden until the load succeeded, so a failed load cannot be saved over the stored data. */
  loaded = signal(false);
  message = signal('');
  error = signal('');

  ngOnInit() {
    this.api.processData(this.processId()).subscribe({
      next: (d) => {
        this.rows.set(Object.entries(d).map(([key, value]) => ({ key, value })));
        this.loaded.set(true);
      },
      error: (e) => this.error.set('Could not load the data: ' + errorText(e)),
    });
  }

  add() {
    this.rows.update((r) => [...r, { key: '', value: '' }]);
  }
  remove(row: Row) {
    this.rows.update((r) => r.filter((x) => x !== row));
  }

  save() {
    const data = rowsToData(this.rows());
    if (typeof data === 'string') {
      this.error.set(data);
      return;
    }
    this.error.set('');
    this.message.set('');
    this.api.saveProcessData(this.processId(), data).subscribe({
      next: () => {
        this.message.set('Saved at ' + new Date().toLocaleTimeString());
        this.saved.emit(data);
      },
      error: (e) => this.error.set(errorText(e)),
    });
  }
}
