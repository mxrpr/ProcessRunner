import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Users } from './users';

const LIST = [
  { username: 'ann', role: 'admin' },
  { username: 'bob', role: 'editor' },
];

describe('Users', () => {
  async function setup() {
    TestBed.configureTestingModule({
      imports: [Users],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(Users);
    fixture.detectChanges();
    http.expectOne('/api/users').flush(LIST);
    fixture.detectChanges();
    await fixture.whenStable();
    return { fixture, http, el: fixture.nativeElement as HTMLElement };
  }

  it('saves a role when it is picked and shows the old one again when the server refuses', async () => {
    const { fixture, http, el } = await setup();
    const select = el.querySelector<HTMLSelectElement>('select[aria-label="Role of bob"]')!;
    expect(select.value).toBe('editor');
    select.value = 'admin';
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();
    await fixture.whenStable();
    const put = http.expectOne({ method: 'PUT', url: '/api/users/bob' });
    expect(put.request.body).toEqual({ role: 'admin' });
    put.flush({ error: 'refused' }, { status: 409, statusText: 'Conflict' });
    http.expectOne('/api/users').flush(LIST);
    fixture.detectChanges();
    await fixture.whenStable();
    expect(el.querySelector('.error')!.textContent).toContain('refused');
    expect(select.value).toBe('editor');
    http.verify();
  });

  it('sends the new password of the chosen user only', async () => {
    const { fixture, http, el } = await setup();
    const buttons = [...el.querySelectorAll('button')].filter(
      (b) => b.textContent?.trim() === 'Set password',
    );
    expect(buttons.length).toBe(2);
    buttons[1].click();
    fixture.detectChanges();
    await fixture.whenStable();
    const input = el.querySelector<HTMLInputElement>('input[aria-label="New password of bob"]')!;
    expect(el.querySelector('input[aria-label="New password of ann"]')).toBeNull();
    input.value = 'second-password';
    input.dispatchEvent(new Event('input'));
    fixture.componentInstance.setPassword(LIST[1] as never);
    const put = http.expectOne({ method: 'PUT', url: '/api/users/bob' });
    expect(put.request.body).toEqual({ password: 'second-password' });
    put.flush(null);
    http.expectOne('/api/users').flush(LIST);
    fixture.detectChanges();
    await fixture.whenStable();
    expect(el.querySelector('input[type=password][aria-label]')).toBeNull();
    http.verify();
  });
});
