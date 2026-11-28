import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RunView } from './run-view';

const RUN = {
  id: 'r/1',
  processId: 'p1',
  status: 'failed',
  error: 'step b failed',
  startedAt: '2026-01-01T10:00:00Z',
  startedBy: 'ann',
  version: 4,
  steps: [
    {
      nodeId: 'a',
      nodeName: 'Fetch',
      type: 'http_request',
      inputs: { url: 'https://x' },
      outputs: { status: '200' },
      error: '',
      durationMs: 12,
    },
    {
      nodeId: 'b',
      nodeName: '',
      type: 'run_bash_ps',
      inputs: {},
      outputs: {},
      error: 'exit code 3',
      durationMs: 7,
    },
  ],
};

describe('RunView', () => {
  let http: HttpTestingController;

  function setup() {
    TestBed.configureTestingModule({
      imports: [RunView],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(RunView);
    fixture.componentRef.setInput('id', 'r/1');
    fixture.detectChanges();
    return { fixture, el: fixture.nativeElement as HTMLElement };
  }

  it('shows the status, version, error and each step', () => {
    const { fixture, el } = setup();
    http.expectOne('/api/runs/r%2F1').flush(RUN);
    fixture.detectChanges();
    expect(el.querySelector('.badge')!.textContent).toBe('failed');
    expect(el.textContent).toContain('Started by ann');
    expect(el.textContent).toContain('version 4');
    expect(el.querySelector('[role=alert]')!.textContent).toContain('step b failed');
    const rows = [...el.querySelectorAll('tbody tr')];
    expect(rows.length).toBe(2);
    expect(rows[0].textContent).toContain('Fetch');
    expect(rows[0].textContent).toContain('"url": "https://x"');
    expect(rows[0].classList).not.toContain('row-failed');
    // A step without a name shows its node id.
    expect(rows[1].querySelectorAll('td')[1].textContent).toBe('b');
    expect(rows[1].classList).toContain('row-failed');
    expect(rows[1].textContent).toContain('exit code 3');
  });

  it('shows the error when the run cannot be loaded', () => {
    const { fixture, el } = setup();
    http
      .expectOne('/api/runs/r%2F1')
      .flush({ error: 'run not found' }, { status: 404, statusText: 'Not Found' });
    fixture.detectChanges();
    expect(el.querySelector('[role=alert]')!.textContent).toContain('run not found');
    expect(el.querySelector('table')).toBeNull();
  });
});
