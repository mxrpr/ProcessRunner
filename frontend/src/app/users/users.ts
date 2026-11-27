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
                <span class="badge">{{ u.role }}</span>
              </td>
              <td class="actions">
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

  remove(u: User) {
    if (!confirm(`Delete user "${u.username}"?`)) return;
    this.api.deleteUser(u.username).subscribe({
      next: () => this.load(),
      error: (e) => this.error.set(errorText(e)),
    });
  }
}
