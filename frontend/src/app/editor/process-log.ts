import { Component, computed, inject, input, OnInit, signal } from '@angular/core';
import { Api, errorText } from '../api';

export const LEVELS = ['DEBUG', 'INFO', 'WARN', 'ERROR'];

/** The level of a slog text line, or "" when it has none. Values with "=" are quoted by slog,
 * so the first " level=" is the record's own level. */
export function lineLevel(line: string): string {
  return / level=(DEBUG|INFO|WARN|ERROR) /.exec(line)?.[1] ?? '';
}

/** The lines at minLevel or above; minLevel "" keeps every line. */
export function filterLines(lines: string[], minLevel: string): string[] {
  if (!minLevel) return lines;
  const min = LEVELS.indexOf(minLevel);
  return lines.filter((l) => LEVELS.indexOf(lineLevel(l)) >= min);
}

/** The last 500 lines of the log of one saved process (GET /api/processes/{id}/log). */
@Component({
  selector: 'app-process-log',
  template: `
    <div class="row">
      <select
        aria-label="Level filter"
        [value]="level()"
        (change)="level.set($any($event.target).value)"
      >
        <option value="">All levels</option>
        @for (l of levels; track l) {
          <option [value]="l">{{ l.toLowerCase() }} and above</option>
        }
      </select>
      <button class="btn btn-secondary btn-sm" (click)="load()">Refresh</button>
    </div>
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <pre class="log" tabindex="0" aria-label="Process log">
@for (l of shown(); track $index) {<div [class]="'log-' + l.level">{{ l.text }}</div>} @empty {<span class="muted">No log lines.</span>}</pre>
  `,
})
export class ProcessLog implements OnInit {
  private api = inject(Api);
  readonly processId = input.required<string>();
  protected levels = LEVELS;
  lines = signal<string[]>([]);
  level = signal('');
  error = signal('');
  shown = computed(() =>
    filterLines(this.lines(), this.level()).map((text) => ({ text, level: lineLevel(text) })),
  );

  ngOnInit() {
    this.load();
  }

  load() {
    this.error.set('');
    this.api.processLog(this.processId()).subscribe({
      next: (r) => this.lines.set(r.lines),
      error: (e) => this.error.set('Could not load the log: ' + errorText(e)),
    });
  }
}
