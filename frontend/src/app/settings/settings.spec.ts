import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Settings } from './settings';

const STORED = { smtpHost: 'smtp.example.com', smtpSecret: 'smtp', aiProvider: 'openai' };
const SECRETS = [
  { name: 'smtp', host: 'smtp.example.com:587' },
  { name: 'ai', host: 'https://api.anthropic.com' },
];
const HISTORY = [
  {
    changedAt: '2026-01-02T10:00:00Z',
    changedBy: 'root',
    key: 'smtpHost',
    oldValue: '',
    newValue: 'smtp.example.com',
  },
  {
    changedAt: '2026-01-01T10:00:00Z',
    changedBy: 'env import',
    key: 'logLevel',
    oldValue: 'debug',
    newValue: '',
  },
];

describe('Settings', () => {
  async function setup() {
    TestBed.configureTestingModule({
      imports: [Settings],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(Settings);
    fixture.detectChanges();
    http.expectOne('/api/settings').flush(STORED);
    http.expectOne('/api/secrets').flush(SECRETS);
    http.expectOne('/api/settings/history').flush(HISTORY);
    fixture.detectChanges();
    await fixture.whenStable();
    return { fixture, http, el: fixture.nativeElement as HTMLElement };
  }

  it('shows the stored settings, the fields of the chosen AI provider and the history', async () => {
    const { el } = await setup();
    expect(el.querySelector<HTMLInputElement>('input[name=smtpHost]')!.value).toBe(
      'smtp.example.com',
    );
    // aiProvider is openai: the base URL shows, the Claude-only fallback does not.
    expect(el.querySelector('[name=aiBaseURL]')).not.toBeNull();
    expect(el.querySelector('[name=aiFallback]')).toBeNull();
    expect(el.querySelector('[name=serverLogLevel]')).not.toBeNull();
    expect(el.querySelector('[name=timerEnabled]')).toBeNull();
    const rows = [...el.querySelectorAll('tbody tr')].map((r) => r.textContent);
    expect(rows.length).toBe(2);
    expect(rows[0]).toContain('root');
    expect(rows[0]).toMatch(/smtpHost\s*\(not set\)\s*→\s*smtp\.example\.com/);
    expect(rows[1]).toMatch(/env import\s*logLevel\s*debug\s*→\s*\(not set\)/);
  });

  /** Types or picks value in the field of a setting, as a user does. */
  function change(el: HTMLElement, name: string, value: string) {
    const field = el.querySelector<HTMLInputElement | HTMLSelectElement>(`[name=${name}]`)!;
    field.value = value;
    field.dispatchEvent(new Event('change'));
  }

  it('saves only the set values, trimmed, and shows what the server stored', async () => {
    const { fixture, http, el } = await setup();
    expect(el.querySelector<HTMLSelectElement>('[name=smtpSecret]')!.value).toBe('smtp');
    change(el, 'smtpHost', '  mail.other.example ');
    change(el, 'smtpSecret', '');
    change(el, 'smtpPort', '587');
    fixture.componentInstance.save();
    const req = http.expectOne({ method: 'PUT', url: '/api/settings' });
    expect(req.request.body).toEqual({
      smtpHost: 'mail.other.example',
      smtpPort: '587',
      aiProvider: 'openai',
    });
    req.flush({ smtpHost: 'mail.other.example', smtpPort: '587', aiProvider: 'openai' });
    http.expectOne('/api/settings/history').flush(HISTORY.slice(0, 1));
    fixture.detectChanges();
    expect(el.textContent).toContain('Saved.');
    expect(el.querySelectorAll('tbody tr').length).toBe(1);
    http.verify();
  });

  it('shows the error of a refused save and keeps the form', async () => {
    const { fixture, http, el } = await setup();
    change(el, 'aiModel', 'no such model');
    fixture.componentInstance.save();
    http
      .expectOne({ method: 'PUT', url: '/api/settings' })
      .flush({ error: 'secret smtp does not exist' }, { status: 400, statusText: 'Bad Request' });
    fixture.detectChanges();
    expect(el.querySelector('[role=alert]')!.textContent).toContain('secret smtp does not exist');
    expect(el.querySelector<HTMLInputElement>('[name=aiModel]')!.value).toBe('no such model');
    expect(el.textContent).not.toContain('Saved.');
    http.verify();
  });
});
