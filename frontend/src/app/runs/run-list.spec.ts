import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RunList } from './run-list';

const PROCESSES = [
  { id: 'p1', name: 'Invoices', lastRun: null, nextRun: null },
  { id: 'p2', name: 'Reports', lastRun: null, nextRun: null },
];
const RUNS = [
  {
    id: 'r1',
    processId: 'p1',
    status: 'ok',
    error: '',
    startedAt: '2026-01-01T10:00:00Z',
    startedBy: 'ann',
    stepCount: 2,
    durationMs: 1500,
  },
  {
    id: 'r2',
    processId: 'p2',
    status: 'failed',
    error: 'exit code 3',
    startedAt: '2026-01-01T11:00:00Z',
    startedBy: 'bob',
    stepCount: 0,
    durationMs: 0,
  },
];

describe('RunList', () => {
  let http: HttpTestingController;

  function setup(id?: string) {
    TestBed.configureTestingModule({
      imports: [RunList],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(RunList);
    if (id) fixture.componentRef.setInput('id', id);
    fixture.detectChanges();
    return { fixture, el: fixture.nativeElement as HTMLElement };
  }

  it('lists the recent runs of all processes with names, status and error', () => {
    const { fixture, el } = setup();
    http.expectOne((r) => r.url === '/api/runs' && !r.params.has('process')).flush(RUNS);
    http.expectOne('/api/processes').flush(PROCESSES);
    fixture.detectChanges();
    expect(el.querySelector('h1')!.textContent).toContain('Recent runs');
    const rows = [...el.querySelectorAll('tbody tr')];
    expect(rows.length).toBe(2);
    expect(rows[0].querySelector('.badge')!.textContent).toBe('ok');
    expect(rows[0].querySelector('.badge')!.classList).toContain('badge-ok');
    expect(rows[0].textContent).toContain('Invoices');
    expect(rows[0].textContent).toContain('ann');
    // Steps and Duration, from the summary.
    const cells = (r: Element) => [...r.querySelectorAll('td')].map((c) => c.textContent?.trim());
    expect(cells(rows[0]).slice(4, 6)).toEqual(['2', '1.5 s']);
    expect(cells(rows[1]).slice(4, 6)).toEqual(['0', '0 ms']);
    expect(rows[1].querySelector('.badge')!.textContent).toBe('failed');
    expect(rows[1].textContent).toContain('Reports');
    expect(rows[1].textContent).toContain('exit code 3');
    http.verify();
  });

  it('lists the runs of one process, with its id while the names are missing', () => {
    const { fixture, el } = setup('p2');
    const req = http.expectOne((r) => r.url === '/api/runs');
    expect(req.request.params.get('process')).toBe('p2');
    req.flush(RUNS.slice(1));
    http
      .expectOne('/api/processes')
      .flush({ error: 'down' }, { status: 500, statusText: 'Server Error' });
    fixture.detectChanges();
    expect(el.querySelector('h1')!.textContent).toContain('Runs of p2');
    expect(el.querySelectorAll('thead th').length).toBe(6);
    expect(el.querySelector('[role=alert]')!.textContent).toContain(
      'Could not load the process names: down',
    );
  });

  it('says when there are no runs', () => {
    const { fixture, el } = setup();
    http.expectOne('/api/runs').flush([]);
    http.expectOne('/api/processes').flush(PROCESSES);
    fixture.detectChanges();
    expect(el.textContent).toContain('No runs yet.');
  });
});
