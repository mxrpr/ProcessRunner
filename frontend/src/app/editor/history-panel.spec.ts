import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ProcessVersion } from '../api';
import { HistoryPanel } from './history-panel';

const VERSIONS = [
  { version: 3, name: 'Invoices', savedBy: 'ann', savedAt: '2026-01-03T10:00:00Z', note: '' },
  {
    version: 2,
    name: 'Invoices',
    savedBy: 'bob',
    savedAt: '2026-01-02T10:00:00Z',
    note: 'restored from version 1',
  },
];

describe('HistoryPanel', () => {
  let http: HttpTestingController;

  function setup() {
    TestBed.configureTestingModule({
      imports: [HistoryPanel],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(HistoryPanel);
    fixture.componentRef.setInput('processId', 'a/b');
    const opened: ProcessVersion[] = [];
    const failed: string[] = [];
    fixture.componentInstance.open.subscribe((v) => opened.push(v));
    fixture.componentInstance.failed.subscribe((e) => failed.push(e));
    fixture.detectChanges();
    return { fixture, opened, failed, el: fixture.nativeElement as HTMLElement };
  }

  it('lists the versions newest first and opens the picked one', () => {
    const { fixture, opened, el } = setup();
    http.expectOne('/api/processes/a%2Fb/versions').flush(VERSIONS);
    fixture.componentRef.setInput('viewing', 2);
    fixture.detectChanges();
    const items = [...el.querySelectorAll<HTMLButtonElement>('button.version')];
    expect(items.length).toBe(2);
    expect(items[0].textContent).toContain('Version 3');
    expect(items[0].textContent).toContain('current');
    expect(items[0].textContent).toContain('ann');
    expect(items[1].textContent).not.toContain('current');
    expect(items[1].textContent).toContain('restored from version 1');
    expect(items[1].classList).toContain('viewing');
    expect(items[0].classList).not.toContain('viewing');
    items[1].click();
    expect(opened).toEqual([VERSIONS[1]]);
  });

  it('blocks picking while disabled', () => {
    const { fixture, opened, el } = setup();
    http.expectOne('/api/processes/a%2Fb/versions').flush(VERSIONS);
    fixture.componentRef.setInput('disabled', true);
    fixture.detectChanges();
    const first = el.querySelector<HTMLButtonElement>('button.version')!;
    expect(first.disabled).toBe(true);
    first.click();
    expect(opened).toEqual([]);
  });

  it('reads the list again on load and reports a failure', () => {
    const { fixture, failed, el } = setup();
    http.expectOne('/api/processes/a%2Fb/versions').flush(VERSIONS.slice(1));
    fixture.componentInstance.load();
    http.expectOne('/api/processes/a%2Fb/versions').flush(VERSIONS);
    fixture.detectChanges();
    expect(el.querySelectorAll('button.version').length).toBe(2);
    fixture.componentInstance.load();
    http
      .expectOne('/api/processes/a%2Fb/versions')
      .flush({ error: 'gone' }, { status: 404, statusText: 'Not Found' });
    expect(failed).toEqual(['Could not load the versions: gone']);
    http.verify();
  });

  it('says when there are no versions', () => {
    const { fixture, el } = setup();
    http.expectOne('/api/processes/a%2Fb/versions').flush([]);
    fixture.detectChanges();
    expect(el.textContent).toContain('No versions loaded.');
  });
});
