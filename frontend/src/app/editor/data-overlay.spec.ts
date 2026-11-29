import { TestBed } from '@angular/core/testing';
import { DataOverlay } from './data-overlay';

describe('DataOverlay', () => {
  const create = (data: Record<string, string>) => {
    const f = TestBed.createComponent(DataOverlay);
    f.componentRef.setInput('data', data);
    f.detectChanges();
    return f.nativeElement as HTMLElement;
  };

  it('lists every key with its value, sorted by name, the full value in the title', () => {
    const long = 'x'.repeat(300);
    const el = create({ b: long, a: '1' });
    const rows = [...el.querySelectorAll('[aria-label="Process data"] tbody tr')].map((tr) =>
      [...tr.querySelectorAll('td')].map((td) => [td.textContent?.trim(), td.title]),
    );
    expect(rows).toEqual([
      [
        ['a', 'a'],
        ['1', '1'],
      ],
      [
        ['b', 'b'],
        [long, long],
      ],
    ]);
    expect(el.textContent).not.toContain('No data yet.');
  });

  it('says so when the process has no data', () => {
    const el = create({});
    expect(el.querySelector('table')).toBeNull();
    expect(el.textContent).toContain('No data yet.');
  });
});
