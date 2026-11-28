import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { Api } from '../api';
import { Login } from './login';

describe('Login', () => {
  async function setup() {
    TestBed.configureTestingModule({
      imports: [Login],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    const fixture = TestBed.createComponent(Login);
    fixture.detectChanges();
    await fixture.whenStable();
    const el = fixture.nativeElement as HTMLElement;
    const type = (name: string, value: string) => {
      const input = el.querySelector<HTMLInputElement>(`input[name=${name}]`)!;
      input.value = value;
      input.dispatchEvent(new Event('input'));
    };
    type('username', 'ann');
    type('password', 'secret-pw');
    el.querySelector('form')!.dispatchEvent(new Event('submit'));
    const login = http.expectOne({ method: 'POST', url: '/api/login' });
    expect(login.request.body).toEqual({ username: 'ann', password: 'secret-pw' });
    return { fixture, http, navigate, login, el };
  }

  it('loads the user and goes to the start page', async () => {
    const { http, navigate, login } = await setup();
    login.flush(null);
    http.expectOne('/api/me').flush({ username: 'ann', role: 'editor' });
    expect(TestBed.inject(Api).me()).toEqual({ username: 'ann', role: 'editor' });
    expect(navigate).toHaveBeenCalledWith(['/']);
    http.verify();
  });

  it('shows the error of a refused login and can try again', async () => {
    const { fixture, http, navigate, login, el } = await setup();
    login.flush({ error: 'wrong user or password' }, { status: 401, statusText: 'Unauthorized' });
    fixture.detectChanges();
    expect(el.querySelector('[role=alert]')!.textContent).toContain('wrong user or password');
    expect(el.querySelector<HTMLButtonElement>('button[type=submit]')!.disabled).toBe(false);
    expect(navigate).not.toHaveBeenCalled();
    http.verify();
  });
});
