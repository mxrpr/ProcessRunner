import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Secrets } from './secrets';

const LIST = [
  { name: 'smtp', host: 'smtp.example.com:587' },
  { name: 'hook', host: 'webhook' },
];

describe('Secrets', () => {
  async function setup() {
    TestBed.configureTestingModule({
      imports: [Secrets],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(Secrets);
    fixture.detectChanges();
    http.expectOne('/api/secrets').flush(LIST);
    fixture.detectChanges();
    await fixture.whenStable();
    const el = fixture.nativeElement as HTMLElement;
    const type = (name: string, value: string) => {
      const input = el.querySelector<HTMLInputElement>(`input[name=${name}]`)!;
      input.value = value;
      input.dispatchEvent(new Event('input'));
    };
    return { fixture, http, el, type };
  }

  it('lists names and hosts, never values', async () => {
    const { el } = await setup();
    const rows = [...el.querySelectorAll('tbody tr')].map((r) => r.textContent);
    expect(rows.length).toBe(2);
    expect(rows[0]).toContain('smtp.example.com:587');
    expect(rows[1]).toMatch(/hook\s*webhook/);
  });

  it('saves a secret trimmed, clears the form and reads the list again', async () => {
    const { fixture, http, el, type } = await setup();
    type('name', ' api ');
    type('host', ' https://api.example.com ');
    type('value', ' v a l ');
    // As after typing in the browser: the form shows what was typed before it is sent.
    fixture.detectChanges();
    el.querySelector('form')!.dispatchEvent(new Event('submit'));
    const put = http.expectOne({ method: 'PUT', url: '/api/secrets/api' });
    expect(put.request.body).toEqual({ value: ' v a l ', host: 'https://api.example.com' });
    put.flush(null);
    http
      .expectOne('/api/secrets')
      .flush([...LIST, { name: 'api', host: 'https://api.example.com' }]);
    fixture.detectChanges();
    await fixture.whenStable();
    expect(el.querySelectorAll('tbody tr').length).toBe(3);
    expect(el.querySelector<HTMLInputElement>('input[name=value]')!.value).toBe('');
    http.verify();
  });

  it('shows the error of a refused save and keeps the form', async () => {
    const { fixture, http, el, type } = await setup();
    type('name', 'bad');
    type('host', 'nohost');
    type('value', 'x');
    el.querySelector('form')!.dispatchEvent(new Event('submit'));
    http
      .expectOne('/api/secrets/bad')
      .flush({ error: 'host must be scheme://host' }, { status: 400, statusText: 'Bad Request' });
    fixture.detectChanges();
    await fixture.whenStable();
    expect(el.querySelector('[role=alert]')!.textContent).toContain('host must be scheme://host');
    expect(el.querySelector<HTMLInputElement>('input[name=host]')!.value).toBe('nohost');
    http.verify();
  });

  it('deletes a secret only after confirming', async () => {
    const { fixture, http, el } = await setup();
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    const del = () => [...el.querySelectorAll<HTMLButtonElement>('tbody button')][1].click();
    del();
    http.verify();
    confirm.mockReturnValue(true);
    del();
    http.expectOne({ method: 'DELETE', url: '/api/secrets/hook' }).flush(null);
    http.expectOne('/api/secrets').flush(LIST.slice(0, 1));
    fixture.detectChanges();
    expect(el.querySelectorAll('tbody tr').length).toBe(1);
    confirm.mockRestore();
  });
});
