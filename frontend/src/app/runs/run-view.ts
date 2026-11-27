import { DatePipe, JsonPipe } from '@angular/common';
import { Component, inject, input, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Api, errorText, Run } from '../api';
import { formatDuration, runDurationMs } from '../format';

@Component({
  selector: 'app-run-view',
  imports: [DatePipe, JsonPipe, RouterLink],
  template: `
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    @if (run(); as r) {
      <div class="page-head">
        <h1>Run {{ r.startedAt | date: 'medium' }}</h1>
        <span class="badge" [class]="'badge-' + r.status">{{ r.status }}</span>
      </div>
      <p class="muted">
        Started by {{ r.startedBy || 'unknown' }} · {{ duration(runMs(r)) }} ·
        <a [routerLink]="['/processes', r.processId]">Process</a>
        @if (r.version) {
          version {{ r.version }}
        }
        ·
        <a [routerLink]="['/processes', r.processId, 'runs']">All runs</a>
      </p>
      @if (r.error) {
        <p class="error" role="alert">{{ r.error }}</p>
      }
      <div class="card">
        <table class="table">
          <thead>
            <tr>
              <th>#</th>
              <th>Step</th>
              <th>Type</th>
              <th>Inputs</th>
              <th>Outputs</th>
              <th>Error</th>
              <th>ms</th>
            </tr>
          </thead>
          <tbody>
            @for (s of r.steps; track $index) {
              <tr [class.row-failed]="!!s.error">
                <td>{{ $index + 1 }}</td>
                <td>{{ s.nodeName || s.nodeId }}</td>
                <td>
                  <code>{{ s.type }}</code>
                </td>
                <td>
                  <pre>{{ s.inputs | json }}</pre>
                </td>
                <td>
                  <pre>{{ s.outputs | json }}</pre>
                </td>
                <td class="text-failed">{{ s.error }}</td>
                <td>{{ s.durationMs }}</td>
              </tr>
            } @empty {
              <tr>
                <td colspan="7" class="empty">No steps.</td>
              </tr>
            }
          </tbody>
        </table>
      </div>
    }
  `,
})
export class RunView implements OnInit {
  private api = inject(Api);
  readonly id = input.required<string>();
  run = signal<Run | null>(null);
  error = signal('');
  protected duration = formatDuration;
  protected runMs = runDurationMs;

  ngOnInit() {
    this.api.run(this.id()).subscribe({
      next: (r) => this.run.set(r),
      error: (e) => this.error.set(errorText(e)),
    });
  }
}
