import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { Api, credentialsInterceptor } from './api';

describe('Api', () => {
  let api: Api;
  let http: HttpTestingController;
  let navigate: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        provideHttpClient(withInterceptors([credentialsInterceptor])),
        provideHttpClientTesting(),
      ],
    });
    api = TestBed.inject(Api);
    http = TestBed.inject(HttpTestingController);
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
  });
  afterEach(() => http.verify());

  it('encodes ids and names in paths', () => {
    api.process('a/b?c').subscribe();
    http.expectOne('/api/processes/a%2Fb%3Fc').flush({});
    api.version('x#1', 2).subscribe();
    http.expectOne('/api/processes/x%231/versions/2').flush({});
    api.processData('../d').subscribe();
    http.expectOne('/api/processes/..%2Fd/data').flush({});
    api.run('r/1').subscribe();
    http.expectOne('/api/runs/r%2F1').flush({});
    api.deleteUser('ann&bob').subscribe();
    http.expectOne({ method: 'DELETE', url: '/api/users/ann%26bob' }).flush(null);
    api.putSecret('a b', 'v', 'h').subscribe();
    http.expectOne({ method: 'PUT', url: '/api/secrets/a%20b' }).flush(null);
  });

  it('sends the method and body of each change', () => {
    api.saveProcess('p1', 'Invoices', '<xml/>', 'restored from version 2').subscribe();
    const save = http.expectOne('/api/processes/p1');
    expect(save.request.method).toBe('PUT');
    expect(save.request.body).toEqual({
      name: 'Invoices',
      xml: '<xml/>',
      note: 'restored from version 2',
    });
    save.flush({});

    api.runProcess('p1').subscribe();
    const run = http.expectOne('/api/processes/p1/run');
    expect(run.request.method).toBe('POST');
    expect(run.request.body).toEqual({});
    run.flush({});

    api.saveProcessData('p1', { a: '1', b: '2' }).subscribe();
    const data = http.expectOne('/api/processes/p1/data');
    expect(data.request.method).toBe('PUT');
    expect(data.request.body).toEqual({ a: '1', b: '2' });
    data.flush(null);

    api.updateUser('bob', { role: 'viewer' }).subscribe();
    const user = http.expectOne('/api/users/bob');
    expect(user.request.method).toBe('PUT');
    expect(user.request.body).toEqual({ role: 'viewer' });
    user.flush(null);

    api.createWebhook('p1').subscribe();
    const hook = http.expectOne('/api/processes/p1/webhook');
    expect(hook.request.method).toBe('POST');
    hook.flush({ path: '/api/hooks/t' });

    api.deleteWebhook('p1').subscribe();
    expect(http.expectOne('/api/processes/p1/webhook').request.method).toBe('DELETE');
  });

  it('sends the session cookie', () => {
    api.processes().subscribe();
    expect(http.expectOne('/api/processes').request.withCredentials).toBe(true);
  });

  it('logs out and goes to the login page on a 401', () => {
    api.me.set({ username: 'ann', role: 'admin' });
    api.processes().subscribe({ error: () => {} });
    http.expectOne('/api/processes').flush(null, { status: 401, statusText: 'Unauthorized' });
    expect(api.me()).toBeNull();
    expect(navigate).toHaveBeenCalledWith(['/login']);
  });

  it('stays on the page on other errors and on a refused login', () => {
    api.me.set({ username: 'ann', role: 'admin' });
    api.processes().subscribe({ error: () => {} });
    http.expectOne('/api/processes').flush(null, { status: 403, statusText: 'Forbidden' });
    api.login('ann', 'wrong').subscribe({ error: () => {} });
    http.expectOne('/api/login').flush(null, { status: 401, statusText: 'Unauthorized' });
    expect(api.me()).toEqual({ username: 'ann', role: 'admin' });
    expect(navigate).not.toHaveBeenCalled();
  });
});
