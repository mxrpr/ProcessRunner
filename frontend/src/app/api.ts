import { HttpClient, HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { inject, Injectable, signal } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { catchError, map, of, tap } from 'rxjs';

export type Role = 'admin' | 'editor' | 'viewer';
export interface User {
  username: string;
  role: Role;
}
export interface ProcessSummary {
  id: string;
  name: string;
  lastRun: { id: string; status: RunStatus; startedAt: string } | null;
  /** The next scheduled run of an enabled timer process. */
  nextRun: string | null;
}
export interface Process {
  id: string;
  name: string;
  xml: string;
  /** The user who last saved it; scheduled and webhook runs run as this user. */
  savedBy: string;
  currentVersion: number;
  /** A webhook URL exists; the URL itself is only returned when it is created. */
  hasWebhook: boolean;
}
/** One saved state of a process; xml only from GET .../versions/{v}. */
export interface ProcessVersion {
  version: number;
  name: string;
  xml?: string;
  savedBy: string;
  savedAt: string;
  note: string;
}
/** A soft-deleted process (admin list). */
export interface DeletedProcess {
  id: string;
  name: string;
  deletedAt: string;
}
export interface Step {
  nodeId: string;
  nodeName: string;
  type: string;
  inputs: unknown;
  outputs: unknown;
  error: string;
  durationMs: number;
}
/** running: stored at the start; a run cut off by a server stop becomes failed at the next start. */
export type RunStatus = 'running' | 'ok' | 'failed';
export interface Run {
  id: string;
  processId: string;
  status: RunStatus;
  error: string;
  startedAt: string;
  startedBy: string;
  /** The process version that ran; runs from before versions existed have none. */
  version?: number;
  steps: Step[];
}
/** A run as GET /api/runs lists it: without its steps (GET /api/runs/{id} has them). */
export interface RunSummary {
  id: string;
  processId: string;
  status: RunStatus;
  error: string;
  startedAt: string;
  startedBy: string;
  stepCount: number;
  /** The sum of the top-level steps, as runDurationMs computes it from a whole run. */
  durationMs: number;
}
/** A run that has not finished yet (GET /api/runs/active). */
export interface ActiveRun {
  id: string;
  processId: string;
  processName: string;
  startedBy: string;
  startedAt: string;
  currentNodeId: string;
  currentNodeName: string;
  stepCount: number;
}
/** GET /api/stats: host and server figures plus run counts. */
export interface Stats {
  host: {
    cpuPercent: number;
    memTotalBytes: number;
    memUsedBytes: number;
    load1: number;
    load5: number;
    load15: number;
    uptimeSec: number;
    diskTotalBytes: number;
    diskFreeBytes: number;
    numCPU: number;
  };
  server: {
    pid: number;
    uptimeSec: number;
    rssBytes: number;
    heapBytes: number;
    goroutines: number;
    goVersion: string;
  };
  runs: {
    total: number;
    today: number;
    failedToday: number;
    active: number;
    avgDurationMsToday: number;
  };
  processes: number;
}
export type Data = Record<string, string>;
/** A secret as the API lists it: the value never leaves the server. */
export interface SecretInfo {
  name: string;
  host: string;
}
/** Setting name to value (GET and PUT /api/settings); a setting that is not set is missing. */
export type Settings = Record<string, string>;
/** One change of a global setting; '' is "not set". */
export interface SettingChange {
  changedAt: string;
  changedBy: string;
  key: string;
  oldValue: string;
  newValue: string;
}

/** Text of an API error: the backend's `{error}` body, else the HTTP status text. */
export function errorText(e: unknown): string {
  if (e instanceof HttpErrorResponse) {
    return (
      e.error?.error ?? (e.status === 0 ? 'Server not reachable' : `${e.status} ${e.statusText}`)
    );
  }
  return String(e);
}

@Injectable({ providedIn: 'root' })
export class Api {
  private http = inject(HttpClient);
  /** The logged-in user, set by the auth guard and login; null when logged out. */
  readonly me = signal<User | null>(null);

  canEdit() {
    return this.me()?.role === 'admin' || this.me()?.role === 'editor';
  }
  isAdmin() {
    return this.me()?.role === 'admin';
  }

  login(username: string, password: string) {
    return this.http.post('/api/login', { username, password });
  }
  logout() {
    return this.http.post('/api/logout', {}).pipe(tap(() => this.me.set(null)));
  }
  loadMe() {
    return this.http.get<User>('/api/me').pipe(tap((u) => this.me.set(u)));
  }

  processes() {
    return this.http.get<ProcessSummary[]>('/api/processes');
  }
  process(id: string) {
    return this.http.get<Process>(`/api/processes/${encodeURIComponent(id)}`);
  }
  createProcess(name: string, xml: string) {
    return this.http.post<Process>('/api/processes', { name, xml });
  }
  /** Saves a new version; the note is stored with it. */
  saveProcess(id: string, name: string, xml: string, note = '') {
    return this.http.put<Process>(`/api/processes/${encodeURIComponent(id)}`, { name, xml, note });
  }
  /** Soft delete: an admin can undelete it. */
  deleteProcess(id: string) {
    return this.http.delete(`/api/processes/${encodeURIComponent(id)}`);
  }
  deletedProcesses() {
    return this.http.get<DeletedProcess[]>('/api/processes/deleted');
  }
  undeleteProcess(id: string) {
    return this.http.post(`/api/processes/${encodeURIComponent(id)}/undelete`, {});
  }
  /** Newest first, without xml. */
  versions(id: string) {
    return this.http.get<ProcessVersion[]>(`/api/processes/${encodeURIComponent(id)}/versions`);
  }
  version(id: string, version: number) {
    return this.http.get<ProcessVersion>(
      `/api/processes/${encodeURIComponent(id)}/versions/${version}`,
    );
  }
  /** Creates the webhook URL, or replaces it (the old one stops working); the only time its path is returned. */
  createWebhook(id: string) {
    return this.http.post<{ path: string }>(`/api/processes/${encodeURIComponent(id)}/webhook`, {});
  }
  deleteWebhook(id: string) {
    return this.http.delete(`/api/processes/${encodeURIComponent(id)}/webhook`);
  }
  runProcess(id: string) {
    return this.http.post<Run>(`/api/processes/${encodeURIComponent(id)}/run`, {});
  }

  /** Runs of one process, or the newest 50 of all processes when processId is not given. */
  runs(processId?: string) {
    return this.http.get<RunSummary[]>('/api/runs', processId ? { params: { process: processId } } : {});
  }
  activeRuns() {
    return this.http.get<ActiveRun[]>('/api/runs/active');
  }
  stats() {
    return this.http.get<Stats>('/api/stats');
  }
  run(id: string) {
    return this.http.get<Run>(`/api/runs/${encodeURIComponent(id)}`);
  }

  processData(processId: string) {
    return this.http.get<Data>(`/api/processes/${encodeURIComponent(processId)}/data`);
  }
  saveProcessData(processId: string, data: Data) {
    return this.http.put(`/api/processes/${encodeURIComponent(processId)}/data`, data);
  }
  /** The last lines of the process log (slog text lines), oldest first. */
  processLog(processId: string, lines = 500) {
    return this.http.get<{ lines: string[] }>(
      `/api/processes/${encodeURIComponent(processId)}/log`,
      { params: { lines } },
    );
  }

  users() {
    return this.http.get<User[]>('/api/users');
  }
  createUser(username: string, password: string, role: Role) {
    return this.http.post('/api/users', { username, password, role });
  }
  /** Sets the role, the password or both; the server then logs that user out everywhere. */
  updateUser(name: string, change: { role?: Role; password?: string }) {
    return this.http.put(`/api/users/${encodeURIComponent(name)}`, change);
  }
  deleteUser(name: string) {
    return this.http.delete(`/api/users/${encodeURIComponent(name)}`);
  }

  secrets() {
    return this.http.get<SecretInfo[]>('/api/secrets');
  }
  putSecret(name: string, value: string, host: string) {
    return this.http.put(`/api/secrets/${encodeURIComponent(name)}`, { value, host });
  }
  deleteSecret(name: string) {
    return this.http.delete(`/api/secrets/${encodeURIComponent(name)}`);
  }

  /** The global settings: the defaults of every process. For editors and admins. */
  settings() {
    return this.http.get<Settings>('/api/settings');
  }
  /** Replaces all global settings and returns them as stored. */
  saveSettings(settings: Settings) {
    return this.http.put<Settings>('/api/settings', settings);
  }
  /** The newest 200 changes, newest first. */
  settingsHistory() {
    return this.http.get<SettingChange[]>('/api/settings/history');
  }
}

/** Sends the session cookie and sends the user to /login when the session has expired. */
export const credentialsInterceptor: HttpInterceptorFn = (req, next) => {
  const router = inject(Router);
  const api = inject(Api);
  return next(req.clone({ withCredentials: true })).pipe(
    tap({
      error: (e) => {
        if (e instanceof HttpErrorResponse && e.status === 401 && req.url !== '/api/login') {
          api.me.set(null);
          router.navigate(['/login']);
        }
      },
    }),
  );
};

export const authGuard: CanActivateFn = () => {
  const router = inject(Router);
  // Any failure (401, server down) leads to the login page, which shows the error of the next attempt.
  return inject(Api)
    .loadMe()
    .pipe(
      map(() => true),
      catchError(() => of(router.parseUrl('/login'))),
    );
};

export const adminGuard: CanActivateFn = () =>
  inject(Api).isAdmin() || inject(Router).parseUrl('/');
