import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Api, Role } from '../api';
import { WebhookPanel } from './webhook-panel';

describe('WebhookPanel', () => {
  let http: HttpTestingController;
  let failed: string[];
  let notices: string[];

  function setup(processId: string, hasWebhook: boolean, role: Role = 'editor') {
    TestBed.configureTestingModule({
      imports: [WebhookPanel],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(Api).me.set({ username: 'u', role });
    const fixture = TestBed.createComponent(WebhookPanel);
    fixture.componentRef.setInput('processId', processId);
    fixture.componentRef.setInput('hasWebhook', hasWebhook);
    failed = [];
    notices = [];
    fixture.componentInstance.failed.subscribe((e) => failed.push(e));
    fixture.componentInstance.notice.subscribe((m) => notices.push(m));
    fixture.detectChanges();
    return { fixture, el: fixture.nativeElement as HTMLElement };
  }

  const button = (el: HTMLElement, text: string) =>
    [...el.querySelectorAll('button')].find((b) => b.textContent?.trim() === text);

  async function settle(fixture: { detectChanges(): void; whenStable(): Promise<unknown> }) {
    await fixture.whenStable();
    fixture.detectChanges();
  }

  it('asks to save a new process first', () => {
    const { el } = setup('new', false);
    expect(el.textContent).toContain('Save the process first to create its URL.');
    expect(button(el, 'Create URL')!.disabled).toBe(true);
  });

  it('creates the URL and shows it in full once', async () => {
    const { fixture, el } = setup('a/b', false);
    expect(el.textContent).toContain('This process has no URL yet.');
    expect(button(el, 'Remove URL')).toBeUndefined();
    button(el, 'Create URL')!.click();
    http
      .expectOne({ method: 'POST', url: '/api/processes/a%2Fb/webhook' })
      .flush({ path: '/api/hooks/tok123' });
    await settle(fixture);
    const url = el.querySelector<HTMLInputElement>('input[aria-label="Webhook URL"]')!;
    expect(url.value).toBe(location.origin + '/api/hooks/tok123');
    expect(el.textContent).toContain('Shown only once.');
    expect(el.textContent).toContain('A new URL replaces it');
    expect(button(el, 'New URL')).toBeDefined();
    expect(fixture.componentInstance.hasWebhook()).toBe(true);
    expect(fixture.componentInstance.busy()).toBe(false);
    http.verify();
  });

  it('reports a refused create and shows no URL', async () => {
    const { fixture, el } = setup('p1', false);
    button(el, 'Create URL')!.click();
    http
      .expectOne('/api/processes/p1/webhook')
      .flush({ error: 'only admins may' }, { status: 403, statusText: 'Forbidden' });
    await settle(fixture);
    expect(failed).toEqual(['', 'Could not create the webhook URL: only admins may']);
    expect(el.querySelector('input[aria-label="Webhook URL"]')).toBeNull();
    expect(fixture.componentInstance.hasWebhook()).toBe(false);
  });

  it('removes the URL', async () => {
    const { fixture, el } = setup('p1', true);
    fixture.componentRef.setInput('url', 'http://x/api/hooks/old');
    fixture.detectChanges();
    button(el, 'Remove URL')!.click();
    http.expectOne({ method: 'DELETE', url: '/api/processes/p1/webhook' }).flush(null);
    await settle(fixture);
    expect(el.textContent).toContain('This process has no URL yet.');
    expect(el.querySelector('input[aria-label="Webhook URL"]')).toBeNull();
    expect(button(el, 'Remove URL')).toBeUndefined();
    http.verify();
  });

  it('copies the URL, and says how when the clipboard is not there', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      const { fixture, el } = setup('p1', true);
      fixture.componentRef.setInput('url', 'http://x/api/hooks/tok');
      fixture.detectChanges();
      button(el, 'Copy')!.click();
      await settle(fixture);
      expect(writeText).toHaveBeenCalledWith('http://x/api/hooks/tok');
      expect(notices).toEqual(['URL copied.']);
      writeText.mockRejectedValue(new Error('denied'));
      button(el, 'Copy')!.click();
      await settle(fixture);
      expect(failed).toEqual(['Could not copy: select the URL and copy it.']);
    } finally {
      delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it('shows a viewer no buttons', () => {
    const { el } = setup('p1', true, 'viewer');
    expect(el.textContent).toContain('This process has a URL.');
    expect(el.querySelectorAll('button').length).toBe(0);
  });
});
