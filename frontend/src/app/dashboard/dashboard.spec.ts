import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Api } from '../api';
import { Dashboard } from './dashboard';

const PROCESSES = [
  {
    id: 'p1',
    name: 'Invoices',
    lastRun: { id: 'r1', status: 'ok', startedAt: '2026-01-01T00:00:00Z' },
    nextRun: null,
  },
  { id: 'p2', name: 'Reports', lastRun: null, nextRun: '2026-01-02T12:00:00Z' },
];
const RUNS = [
  {
    id: 'r1',
    processId: 'p1',
    status: 'ok',
    error: '',
    startedAt: '2026-01-01T00:00:00Z',
    startedBy: 'alice',
    stepCount: 4,
    durationMs: 12300,
  },
  {
    id: 'r2',
    processId: 'p2',
    status: 'failed',
    error: 'x',
    startedAt: '2026-01-01T00:00:00Z',
    startedBy: 'bob',
    stepCount: 0,
    durationMs: 850,
  },
];

const STATS = {
  host: {
    cpuPercent: 42.5,
    memTotalBytes: 8 * 1024 ** 3,
    memUsedBytes: 2 * 1024 ** 3,
    load1: 0.5,
    load5: 0.25,
    load15: 0.1,
    uptimeSec: 7200,
    diskTotalBytes: 100 * 1024 ** 3,
    diskFreeBytes: 40 * 1024 ** 3,
    numCPU: 4,
  },
  server: {
    pid: 1,
    uptimeSec: 90,
    rssBytes: 30 * 1024 ** 2,
    heapBytes: 1024 ** 2,
    goroutines: 7,
    goVersion: 'go1.26',
  },
  runs: { total: 10, today: 3, failedToday: 1, active: 0, avgDurationMsToday: 1500 },
  processes: 2,
};

describe('Dashboard', () => {
  let http: HttpTestingController;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      imports: [Dashboard],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(Api).me.set({ username: 'ed', role: 'editor' });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  /** Answers the four polled requests; stats is left pending when stats is undefined. */
  function flushTick(stats?: object) {
    if (stats) http.expectOne('/api/stats').flush(stats);
    http.expectOne('/api/runs/active').flush([]);
    http.expectOne('/api/processes').flush(PROCESSES);
    http.expectOne('/api/runs').flush(RUNS);
  }

  it('polls every 5s, skips a tick while a request is pending, and stops on destroy', () => {
    const fixture = TestBed.createComponent(Dashboard);
    vi.advanceTimersByTime(0);
    http.expectOne('/api/stats').flush({ error: 'boom' }, { status: 500, statusText: 'Error' });
    flushTick();
    fixture.detectChanges();
    const text = fixture.nativeElement.textContent;
    expect(text).toContain('Statistics: boom');
    expect(text).toContain('Invoices');
    expect(text).toContain('Reports');
    expect(text).toContain('Nothing is running right now.');
    expect(text).toContain('bob');
    // The next run of the timer process; the other one has none.
    const next = [...fixture.nativeElement.querySelectorAll('tr')].map((r: HTMLElement) =>
      r.querySelectorAll('td')[2]?.textContent?.trim(),
    );
    expect(next).toContain('-');
    expect(next.some((t) => t?.startsWith('Jan 2, 2026'))).toBe(true);

    vi.advanceTimersByTime(5000);
    flushTick(); // stats stays pending
    vi.advanceTimersByTime(5000);
    expect(http.match('/api/stats').length).toBe(1); // still the one from the last tick
    flushTick();
    vi.advanceTimersByTime(5000);
    flushTick(STATS);
    fixture.detectChanges();
    const cards = fixture.nativeElement.textContent;
    expect(cards).not.toContain('Statistics: boom');
    expect(cards).toContain('42.5 %');
    expect(cards).toContain('2.0 GiB / 8.0 GiB');
    expect(cards).toContain('40.0 GiB / 100.0 GiB');
    expect(cards).toContain('1m 30s');
    expect(cards).toContain('1 failed');

    fixture.destroy();
    vi.advanceTimersByTime(20_000);
    http.verify();
  });

  it('does not poll while the tab is hidden', () => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    try {
      TestBed.createComponent(Dashboard);
      vi.advanceTimersByTime(10_000);
      http.verify();
    } finally {
      delete (document as { hidden?: boolean }).hidden;
    }
  });

  it('lists a running run under Running processes only, not again under Recent runs', () => {
    const fixture = TestBed.createComponent(Dashboard);
    vi.advanceTimersByTime(0);
    http.expectOne('/api/stats').flush(STATS);
    http.expectOne('/api/runs/active').flush([
      {
        id: 'r3',
        processId: 'p1',
        processName: 'Invoices',
        startedBy: 'carol',
        startedAt: '2026-01-01T00:00:00Z',
        currentNodeId: 'n1',
        currentNodeName: 'Fetch',
        stepCount: 1,
      },
    ]);
    http.expectOne('/api/processes').flush(PROCESSES);
    http
      .expectOne('/api/runs')
      .flush([{ ...RUNS[0], id: 'r3', status: 'running', startedBy: 'carol' }, ...RUNS]);
    fixture.detectChanges();
    const text = fixture.nativeElement.textContent;
    expect(text).toContain('Fetch');
    expect(text.split('carol').length - 1).toBe(1);
    expect(text).toContain('alice');
    expect(text).toContain('bob');
  });

  it('shows the duration of each recent run from its summary', () => {
    const fixture = TestBed.createComponent(Dashboard);
    vi.advanceTimersByTime(0);
    flushTick(STATS);
    fixture.detectChanges();
    const recent = [...fixture.nativeElement.querySelectorAll('section')].at(-1) as HTMLElement;
    const durations = [...recent.querySelectorAll('tbody tr')].map((r) =>
      r.querySelectorAll('td')[4].textContent?.trim(),
    );
    expect(durations).toEqual(['12.3 s', '850 ms']);
  });

  it('shows the error when a run is refused', () => {
    const fixture = TestBed.createComponent(Dashboard);
    vi.advanceTimersByTime(0);
    flushTick(STATS);
    fixture.detectChanges();
    const run = [...fixture.nativeElement.querySelectorAll('button')].find(
      (b: HTMLButtonElement) => b.textContent?.trim() === 'Run',
    ) as HTMLButtonElement;
    run.click();
    http
      .expectOne({ method: 'POST', url: '/api/processes/p1/run' })
      .flush(
        { error: 'only admins may run run_bash_ps steps' },
        { status: 403, statusText: 'Forbidden' },
      );
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain(
      'Run "Invoices": only admins may run run_bash_ps steps',
    );
  });
});
