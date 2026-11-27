import { DatePipe } from '@angular/common';
import { Component, computed, inject, input, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Api, errorText, ProcessSummary, Run } from '../api';
import { formatDuration, runDurationMs } from '../format';

/** Runs of one process (/processes/:id/runs), or the newest 50 of all processes (/runs). */
@Component({
  selector: 'app-run-list',
  imports: [DatePipe, RouterLink],
  template: `
    @if (id(); as pid) {
      <h1>
        Runs of <a [routerLink]="['/processes', pid]">{{ names().get(pid) ?? pid }}</a>
      </h1>
    } @else {
      <h1>Recent runs</h1>
    }
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <div class="card">
      <table class="table">
        <thead>
          <tr>
            <th>Status</th>
            @if (!id()) {
              <th>Process</th>
            }
            <th>Started</th>
            <th>Started by</th>
            <th>Steps</th>
            <th>Duration</th>
            <th>Error</th>
          </tr>
        </thead>
        <tbody>
          @for (r of runs(); track r.id) {
            <tr>
              <td>
                <a class="badge" [class]="'badge-' + r.status" [routerLink]="['/runs', r.id]">{{
                  r.status
                }}</a>
              </td>
              @if (!id()) {
                <td>
                  <a [routerLink]="['/processes', r.processId]">{{
                    names().get(r.processId) ?? r.processId
                  }}</a>
                </td>
              }
              <td>
                <a [routerLink]="['/runs', r.id]">{{ r.startedAt | date: 'medium' }}</a>
              </td>
              <td>{{ r.startedBy }}</td>
              <td>{{ r.steps.length }}</td>
              <td>{{ duration(runMs(r)) }}</td>
              <td class="text-failed">{{ r.error }}</td>
            </tr>
          } @empty {
            <tr>
              <td [attr.colspan]="id() ? 6 : 7" class="empty">No runs yet.</td>
            </tr>
          }
        </tbody>
      </table>
    </div>
  `,
})
export class RunList implements OnInit {
  private api = inject(Api);
  /** Route param; absent on /runs. */
  readonly id = input<string>();
  runs = signal<Run[]>([]);
  processes = signal<ProcessSummary[]>([]);
  names = computed(() => new Map(this.processes().map((p) => [p.id, p.name])));
  error = signal('');
  protected duration = formatDuration;
  protected runMs = runDurationMs;

  ngOnInit() {
    this.api.runs(this.id()).subscribe({
      next: (r) => this.runs.set(r),
      error: (e) => this.error.set(errorText(e)),
    });
    // Only for showing names; without it the ids are shown.
    this.api.processes().subscribe({
      next: (p) => this.processes.set(p),
      error: (e) => this.error.set('Could not load the process names: ' + errorText(e)),
    });
  }
}
