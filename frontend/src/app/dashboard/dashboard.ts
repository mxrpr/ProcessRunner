import { DatePipe, DecimalPipe } from '@angular/common';
import { Component, computed, inject, signal, WritableSignal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Router, RouterLink } from '@angular/router';
import { catchError, EMPTY, exhaustMap, filter, Observable, timeout, timer } from 'rxjs';
import { ActiveRun, Api, errorText, ProcessSummary, Run, Stats } from '../api';
import { formatBytes, formatDuration, percent, relativeTime, runDurationMs } from '../format';

const REFRESH_MS = 5000;
/** A request that takes longer is dropped; the next tick tries again. */
const REQUEST_TIMEOUT_MS = 10_000;

@Component({
  selector: 'app-dashboard',
  imports: [DatePipe, DecimalPipe, RouterLink],
  template: `
    <h1>Dashboard</h1>

    @if (statsError()) {
      <p class="error" role="alert">Statistics: {{ statsError() }}</p>
    }
    @if (stats(); as s) {
      <section class="stat-grid" aria-label="System statistics">
        <div class="card stat">
          <span class="stat-label">CPU</span>
          <span class="stat-value">{{ s.host.cpuPercent | number: '1.0-1' }} %</span>
          <div class="bar" role="presentation">
            <span [style.width.%]="clamp(s.host.cpuPercent)"></span>
          </div>
        </div>
        <div class="card stat">
          <span class="stat-label">Memory</span>
          <span class="stat-value"
            >{{ bytes(s.host.memUsedBytes) }} / {{ bytes(s.host.memTotalBytes) }}</span
          >
          <div class="bar" role="presentation">
            <span [style.width.%]="pct(s.host.memUsedBytes, s.host.memTotalBytes)"></span>
          </div>
        </div>
        <div class="card stat">
          <span class="stat-label">Load (1 / 5 / 15 min)</span>
          <span class="stat-value"
            >{{ s.host.load1 | number: '1.2-2' }} / {{ s.host.load5 | number: '1.2-2' }} /
            {{ s.host.load15 | number: '1.2-2' }}</span
          >
          <span class="stat-sub">{{ s.host.numCPU }} CPUs</span>
        </div>
        <div class="card stat">
          <span class="stat-label">Disk free (data dir)</span>
          <span class="stat-value"
            >{{ bytes(s.host.diskFreeBytes) }} / {{ bytes(s.host.diskTotalBytes) }}</span
          >
          <div class="bar" role="presentation">
            <span
              [style.width.%]="
                pct(s.host.diskTotalBytes - s.host.diskFreeBytes, s.host.diskTotalBytes)
              "
            ></span>
          </div>
        </div>
        <div class="card stat">
          <span class="stat-label">Uptime</span>
          <span class="stat-value">{{ duration(s.server.uptimeSec * 1000) }}</span>
          <span class="stat-sub">host {{ duration(s.host.uptimeSec * 1000) }}</span>
        </div>
        <div class="card stat">
          <span class="stat-label">Server</span>
          <span class="stat-value">{{ bytes(s.server.rssBytes) }} RSS</span>
          <span class="stat-sub"
            >heap {{ bytes(s.server.heapBytes) }} · {{ s.server.goroutines }} goroutines ·
            {{ s.server.goVersion }}</span
          >
        </div>
        <div class="card stat">
          <span class="stat-label">Runs today</span>
          <span class="stat-value">{{ s.runs.today }}</span>
          <span class="stat-sub"
            ><span [class.text-failed]="s.runs.failedToday > 0"
              >{{ s.runs.failedToday }} failed</span
            >
            · avg {{ duration(s.runs.avgDurationMsToday) }} · {{ s.runs.total }} total</span
          >
        </div>
        <div class="card stat">
          <span class="stat-label">Processes</span>
          <span class="stat-value">{{ s.processes }}</span>
          <span class="stat-sub">{{ s.runs.active }} running</span>
        </div>
      </section>
    }

    <section class="card">
      <h2>Running processes</h2>
      @if (activeError()) {
        <p class="error" role="alert">{{ activeError() }}</p>
      }
      <table class="table">
        <thead>
          <tr>
            <th>Process</th>
            <th>Current step</th>
            <th>Steps</th>
            <th>Started by</th>
            <th>Elapsed</th>
          </tr>
        </thead>
        <tbody>
          @for (r of active(); track r.id) {
            <tr>
              <td>
                <span class="badge badge-running">running</span>
                <a [routerLink]="['/processes', r.processId]">{{ r.processName || r.processId }}</a>
              </td>
              <td>{{ r.currentNodeName || r.currentNodeId }}</td>
              <td>{{ r.stepCount }}</td>
              <td>{{ r.startedBy }}</td>
              <td>{{ duration(now() - parse(r.startedAt)) }}</td>
            </tr>
          } @empty {
            <tr>
              <td colspan="5" class="empty">Nothing is running right now.</td>
            </tr>
          }
        </tbody>
      </table>
    </section>

    <section class="card">
      <div class="card-head">
        <h2>Processes</h2>
        @if (api.canEdit()) {
          <a class="btn btn-primary btn-sm" routerLink="/processes/new">New process</a>
        }
      </div>
      @if (runError()) {
        <p class="error" role="alert">{{ runError() }}</p>
      }
      @if (processesError()) {
        <p class="error" role="alert">{{ processesError() }}</p>
      }
      <table class="table">
        <thead>
          <tr>
            <th>Name</th>
            <th>Last run</th>
            <th>Next run</th>
            <th><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          @for (p of processes(); track p.id) {
            <tr>
              <td>
                <a [routerLink]="['/processes', p.id]">{{ p.name }}</a>
              </td>
              <td>
                @if (p.lastRun; as lr) {
                  <a class="badge" [class]="'badge-' + lr.status" [routerLink]="['/runs', lr.id]">{{
                    lr.status
                  }}</a>
                  <span class="muted" [title]="lr.startedAt | date: 'medium'">
                    {{ ago(lr.startedAt) }}</span
                  >
                } @else {
                  <span class="muted">never</span>
                }
              </td>
              <td>
                @if (p.nextRun) {
                  {{ p.nextRun | date: 'medium' }}
                } @else {
                  <span class="muted">-</span>
                }
              </td>
              <td class="actions">
                <a class="btn btn-secondary btn-sm" [routerLink]="['/processes', p.id]">Open</a>
                @if (api.canEdit()) {
                  <button
                    class="btn btn-primary btn-sm"
                    (click)="run(p)"
                    [disabled]="starting() !== null"
                  >
                    {{ starting() === p.id ? 'Running…' : 'Run' }}
                  </button>
                }
                <a class="btn btn-ghost btn-sm" [routerLink]="['/processes', p.id, 'runs']">Runs</a>
              </td>
            </tr>
          } @empty {
            <tr>
              <td colspan="4" class="empty">No processes yet.</td>
            </tr>
          }
        </tbody>
      </table>
    </section>

    <section class="card">
      <div class="card-head">
        <h2>Recent runs</h2>
        <a class="btn btn-ghost btn-sm" routerLink="/runs">All runs</a>
      </div>
      @if (runsError()) {
        <p class="error" role="alert">{{ runsError() }}</p>
      }
      <table class="table">
        <thead>
          <tr>
            <th>Status</th>
            <th>Process</th>
            <th>Started</th>
            <th>Started by</th>
            <th>Duration</th>
          </tr>
        </thead>
        <tbody>
          @for (r of finished(); track r.id) {
            <tr>
              <td>
                <a class="badge" [class]="'badge-' + r.status" [routerLink]="['/runs', r.id]">{{
                  r.status
                }}</a>
              </td>
              <td>{{ names().get(r.processId) ?? r.processId }}</td>
              <td>
                <a [routerLink]="['/runs', r.id]" [title]="r.startedAt | date: 'medium'">{{
                  ago(r.startedAt)
                }}</a>
              </td>
              <td>{{ r.startedBy }}</td>
              <td>{{ duration(runMs(r)) }}</td>
            </tr>
          } @empty {
            <tr>
              <td colspan="5" class="empty">No runs yet.</td>
            </tr>
          }
        </tbody>
      </table>
    </section>
  `,
})
export class Dashboard {
  protected api = inject(Api);
  private router = inject(Router);

  stats = signal<Stats | null>(null);
  active = signal<ActiveRun[]>([]);
  processes = signal<ProcessSummary[]>([]);
  recent = signal<Run[]>([]);
  statsError = signal('');
  activeError = signal('');
  processesError = signal('');
  runsError = signal('');
  runError = signal('');
  /** Id of the process being started from this page. */
  starting = signal<string | null>(null);
  /** Clock for relative times and elapsed time; set on every refresh. */
  now = signal(Date.now());
  names = computed(() => new Map(this.processes().map((p) => [p.id, p.name])));
  /** Running runs are listed under Running processes, so Recent runs leaves them out. */
  finished = computed(() => this.recent().filter((r) => r.status !== 'running'));

  protected bytes = formatBytes;
  protected duration = formatDuration;
  protected pct = percent;
  protected runMs = runDurationMs;
  protected parse = Date.parse;
  protected clamp = (n: number) => percent(n, 100);
  protected ago = (iso: string) => relativeTime(iso, this.now());

  constructor() {
    // Polls while the tab is visible; takeUntilDestroyed stops it when the page is left.
    const tick = timer(0, REFRESH_MS).pipe(
      filter(() => !document.hidden),
      takeUntilDestroyed(),
    );
    tick.subscribe(() => this.now.set(Date.now()));
    this.poll(tick, () => this.api.stats(), this.stats, this.statsError);
    this.poll(tick, () => this.api.activeRuns(), this.active, this.activeError);
    this.poll(tick, () => this.api.processes(), this.processes, this.processesError);
    this.poll(tick, () => this.api.runs(), this.recent, this.runsError);
  }

  /** One request per tick; a tick is skipped while the previous request is still pending. */
  private poll<T>(
    tick: Observable<number>,
    request: () => Observable<T>,
    target: WritableSignal<T>,
    error: WritableSignal<string>,
  ) {
    tick
      .pipe(
        exhaustMap(() =>
          request().pipe(
            timeout(REQUEST_TIMEOUT_MS),
            catchError((e) => {
              error.set(errorText(e));
              return EMPTY;
            }),
          ),
        ),
      )
      .subscribe((v) => {
        error.set('');
        target.set(v);
      });
  }

  run(p: ProcessSummary) {
    this.starting.set(p.id);
    this.runError.set('');
    this.api.runProcess(p.id).subscribe({
      next: (r) => this.router.navigate(['/runs', r.id]),
      error: (e) => {
        this.runError.set(`Run "${p.name}": ${errorText(e)}`);
        this.starting.set(null);
      },
    });
  }
}
