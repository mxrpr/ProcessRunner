import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Api, Role } from '../api';
import { ProcessList } from './process-list';

const LIVE = [{ id: 'p1', name: 'Invoices', lastRun: null, nextRun: null }];
const DELETED = [
  { id: 'd1', name: 'Old reports', deletedAt: '2026-01-02T10:00:00Z' },
  { id: 'd2', name: 'Old mails', deletedAt: '2026-01-01T10:00:00Z' },
];

describe('ProcessList', () => {
  let http: HttpTestingController;

  function setup(role: Role) {
    TestBed.configureTestingModule({
      imports: [ProcessList],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(Api).me.set({ username: 'u', role });
    const fixture = TestBed.createComponent(ProcessList);
    fixture.detectChanges();
    return fixture;
  }

  it('lists deleted processes for admins and undeletes one', () => {
    const fixture = setup('admin');
    http.expectOne('/api/processes').flush(LIVE);
    http.expectOne('/api/processes/deleted').flush(DELETED);
    fixture.detectChanges();
    const el: HTMLElement = fixture.nativeElement;
    expect(el.textContent).toContain('Deleted processes');
    expect(el.textContent).toContain('Old mails');
    const undelete = [...el.querySelectorAll('button')].filter(
      (b) => b.textContent?.trim() === 'Undelete',
    );
    expect(undelete.length).toBe(2);
    undelete[0].click();
    http.expectOne({ method: 'POST', url: '/api/processes/d1/undelete' }).flush(null);
    // Both lists are read again: the process is live once more.
    http
      .expectOne('/api/processes')
      .flush([...LIVE, { ...LIVE[0], id: 'd1', name: 'Old reports' }]);
    http.expectOne('/api/processes/deleted').flush(DELETED.slice(1));
    fixture.detectChanges();
    expect(el.querySelectorAll('.card')[1].textContent).not.toContain('Old reports');
    expect(el.textContent).toContain('Old mails');
    http.verify();
  });

  it('hides the section when nothing is deleted', () => {
    const fixture = setup('admin');
    http.expectOne('/api/processes').flush(LIVE);
    http.expectOne('/api/processes/deleted').flush([]);
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).not.toContain('Deleted processes');
  });

  it('does not ask for deleted processes as an editor', () => {
    const fixture = setup('editor');
    http.expectOne('/api/processes').flush(LIVE);
    fixture.detectChanges();
    http.verify();
    expect(fixture.nativeElement.textContent).not.toContain('Deleted processes');
  });

  it('shows editors the new and delete controls, and a viewer only the list', () => {
    const editor = setup('editor');
    http.expectOne('/api/processes').flush(LIVE);
    editor.detectChanges();
    expect(editor.nativeElement.textContent).toContain('New process');
    expect(editor.nativeElement.textContent).toContain('Delete');
    TestBed.resetTestingModule();

    const viewer = setup('viewer');
    http.expectOne('/api/processes').flush(LIVE);
    viewer.detectChanges();
    const el: HTMLElement = viewer.nativeElement;
    expect(el.textContent).toContain('Invoices');
    expect(el.textContent).toContain('Runs');
    expect(el.textContent).not.toContain('New process');
    expect(el.querySelectorAll('button').length).toBe(0);
    http.verify();
  });
});
