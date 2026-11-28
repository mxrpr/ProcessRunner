import { Component, inject, OnInit, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Api, errorText, Role, User } from '../api';

@Component({
  selector: 'app-users',
  imports: [FormsModule],
  template: `
    <h1>Users</h1>
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <div class="card">
      <table class="table">
        <thead>
          <tr>
            <th>User</th>
            <th>Role</th>
            <th><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          @for (u of users(); track u.username) {
            <tr>
              <td>{{ u.username }}</td>
              <td>
                <select
                  [ngModel]="u.role"
                  (ngModelChange)="setRole(u, $event)"
                  [attr.aria-label]="'Role of ' + u.username"
                >
                  <option value="viewer">viewer</option>
                  <option value="editor">editor</option>
                  <option value="admin">admin</option>
                </select>
              </td>
              <td class="actions">
                @if (passwordFor() === u.username) {
                  <input
                    type="password"
                    [(ngModel)]="newPassword"
                    (keyup.enter)="setPassword(u)"
                    [attr.aria-label]="'New password of ' + u.username"
                    autocomplete="new-password"
                  />
                  <button class="btn btn-primary btn-sm" (click)="setPassword(u)">Save</button>
                  <button class="btn btn-secondary btn-sm" (click)="passwordFor.set(null)">
                    Cancel
                  </button>
                } @else {
                  <button class="btn btn-secondary btn-sm" (click)="askPassword(u)">
                    Set password
                  </button>
                }
                @if (u.username !== api.me()?.username) {
                  <button class="btn btn-danger btn-sm" (click)="remove(u)">Delete</button>
                }
              </td>
            </tr>
          } @empty {
            <tr>
              <td colspan="3" class="empty">No users.</td>
            </tr>
          }
        </tbody>
      </table>
      <p class="muted">A new role or password logs that user out.</p>
    </div>
    <form class="card form-row" (ngSubmit)="create()">
      <h2>Add user</h2>
      <label class="field"
        >Username
        <input name="username" [(ngModel)]="username" required autocomplete="off" />
      </label>
      <label class="field"
        >Password
        <input
          name="password"
          type="password"
          [(ngModel)]="password"
          required
          autocomplete="new-password"
        />
      </label>
      <label class="field"
        >Role
        <select name="role" [(ngModel)]="role">
          <option value="viewer">viewer</option>
          <option value="editor">editor</option>
          <option value="admin">admin</option>
        </select>
      </label>
      <button class="btn btn-primary" type="submit">Add</button>
    </form>
  `,
})
export class Users implements OnInit {
  protected api = inject(Api);
  users = signal<User[]>([]);
  error = signal('');
  /** The user whose row shows the password field; null when none does. */
  passwordFor = signal<string | null>(null);
  newPassword = '';
  username = '';
  password = '';
  role: Role = 'viewer';

  ngOnInit() {
    this.load();
  }

  load() {
    this.api.users().subscribe({
      next: (u) => this.users.set(u),
      error: (e) => this.error.set(errorText(e)),
    });
  }

  create() {
    this.error.set('');
    this.api.createUser(this.username.trim(), this.password, this.role).subscribe({
      next: () => {
        this.username = '';
        this.password = '';
        this.load();
      },
      error: (e) => this.error.set(errorText(e)),
    });
  }

  setRole(u: User, role: Role) {
    this.error.set('');
    // Shown at once; load() puts the server's role back when the change is refused.
    this.users.update((list) => list.map((x) => (x === u ? { ...u, role } : x)));
    this.api.updateUser(u.username, { role }).subscribe({
      next: () => this.load(),
      error: (e) => {
        this.error.set(errorText(e));
        this.load();
      },
    });
  }

  askPassword(u: User) {
    this.newPassword = '';
    this.passwordFor.set(u.username);
  }

  setPassword(u: User) {
    this.error.set('');
    this.api.updateUser(u.username, { password: this.newPassword }).subscribe({
      next: () => {
        this.passwordFor.set(null);
        this.newPassword = '';
        this.load();
      },
      error: (e) => this.error.set(errorText(e)),
    });
  }

  remove(u: User) {
    if (!confirm(`Delete user "${u.username}"?`)) return;
    this.api.deleteUser(u.username).subscribe({
      next: () => this.load(),
      error: (e) => this.error.set(errorText(e)),
    });
  }
}
