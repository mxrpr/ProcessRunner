import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { switchMap } from 'rxjs';
import { Api, errorText } from '../api';

@Component({
  selector: 'app-login',
  imports: [FormsModule],
  template: `
    <div class="login-page">
      <form class="card login-card" (ngSubmit)="submit()">
        <h1>Process Runner</h1>
        <p class="muted">Sign in to continue.</p>
        <label class="field"
          >User <input name="username" [(ngModel)]="username" required autocomplete="username"
        /></label>
        <label class="field"
          >Password
          <input
            name="password"
            type="password"
            [(ngModel)]="password"
            required
            autocomplete="current-password"
        /></label>
        <button class="btn btn-primary" type="submit" [disabled]="busy()">Log in</button>
        @if (error()) {
          <p class="error" role="alert">{{ error() }}</p>
        }
      </form>
    </div>
  `,
})
export class Login {
  private api = inject(Api);
  private router = inject(Router);
  username = '';
  password = '';
  busy = signal(false);
  error = signal('');

  submit() {
    this.busy.set(true);
    this.error.set('');
    this.api
      .login(this.username, this.password)
      .pipe(switchMap(() => this.api.loadMe()))
      .subscribe({
        next: () => this.router.navigate(['/']),
        error: (e) => {
          this.error.set(errorText(e));
          this.busy.set(false);
        },
      });
  }
}
