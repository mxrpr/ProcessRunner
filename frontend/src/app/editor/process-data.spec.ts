import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Api } from '../api';
import { ProcessData, rowsToData } from './process-data';

describe('rowsToData', () => {
  it('builds the map with trimmed keys', () => {
    expect(
      rowsToData([
        { key: ' a ', value: '1' },
        { key: 'b', value: ' 2' },
      ]),
    ).toEqual({ a: '1', b: ' 2' });
  });

  it('rejects empty and duplicate keys', () => {
    expect(
      rowsToData([
        { key: 'a', value: '1' },
        { key: ' ', value: '2' },
      ]),
    ).toBe('Every row needs a key.');
    expect(
      rowsToData([
        { key: 'a', value: '1' },
        { key: 'a ', value: '2' },
      ]),
    ).toBe('Duplicate key "a".');
  });
});

describe('ProcessData', () => {
  let http: HttpTestingController;
  const create = () => {
    const f = TestBed.createComponent(ProcessData);
    f.componentRef.setInput('processId', 'a b');
    f.detectChanges();
    return f;
  };
  const button = (f: { nativeElement: HTMLElement }, label: string) =>
    [...f.nativeElement.querySelectorAll('button')].find((b) => b.textContent?.trim() === label);

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [ProcessData],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(Api).me.set({ username: 'ed', role: 'editor' });
  });

  it('loads and saves the data of its process, and emits it once saved', () => {
    const f = create();
    const saved: unknown[] = [];
    f.componentInstance.saved.subscribe((d) => saved.push(d));
    http.expectOne({ method: 'GET', url: '/api/processes/a%20b/data' }).flush({ x: '1', y: '2' });
    f.detectChanges();
    button(f, 'Save data')!.click();
    const put = http.expectOne({ method: 'PUT', url: '/api/processes/a%20b/data' });
    expect(put.request.body).toEqual({ x: '1', y: '2' });
    expect(saved).toEqual([]);
    put.flush(null);
    expect(saved).toEqual([{ x: '1', y: '2' }]);
    http.verify();
  });

  it('emits nothing when the save fails', () => {
    const f = create();
    const saved: unknown[] = [];
    f.componentInstance.saved.subscribe((d) => saved.push(d));
    http.expectOne('/api/processes/a%20b/data').flush({ x: '1' });
    f.detectChanges();
    button(f, 'Save data')!.click();
    http
      .expectOne({ method: 'PUT', url: '/api/processes/a%20b/data' })
      .flush({ error: 'disk full' }, { status: 500, statusText: 'Server Error' });
    f.detectChanges();
    expect(saved).toEqual([]);
    expect(f.nativeElement.textContent).toContain('disk full');
  });

  it('offers no save after a failed load, so the stored data cannot be overwritten', () => {
    const f = create();
    http
      .expectOne('/api/processes/a%20b/data')
      .flush({ error: 'nope' }, { status: 404, statusText: 'Not Found' });
    f.detectChanges();
    expect(button(f, 'Save data')).toBeUndefined();
    expect(f.nativeElement.textContent).toContain('Could not load the data: nope');
  });
});
