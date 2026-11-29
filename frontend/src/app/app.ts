import { Component, inject } from '@angular/core';
import { Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { Api, errorText } from './api';

@Component({
  selector: 'app-root',
  imports: [RouterOutlet, RouterLink, RouterLinkActive],
  template: `
    @if (api.me(); as me) {
      <div class="shell">
        <aside class="sidebar">
          <a class="brand" routerLink="/">Process Runner</a>
          <nav aria-label="Main">
            <a routerLink="/" routerLinkActive="active" [routerLinkActiveOptions]="{ exact: true }"
              >Dashboard</a
            >
            <a routerLink="/processes" routerLinkActive="active">Processes</a>
            <a routerLink="/runs" routerLinkActive="active">Runs</a>
            @if (api.isAdmin()) {
              <a routerLink="/users" routerLinkActive="active">Users</a>
              <a routerLink="/secrets" routerLinkActive="active">Secrets</a>
              <a routerLink="/settings" routerLinkActive="active">Settings</a>
            }
            <a routerLink="/help" routerLinkActive="active">Help</a>
          </nav>
        </aside>
        <div class="main-col">
          <header class="topbar">
            <span class="user">{{ me.username }}</span>
            <span class="badge">{{ me.role }}</span>
            <button class="btn btn-secondary btn-sm" (click)="logout()">Log out</button>
          </header>
          <main><router-outlet /></main>
        </div>
      </div>
    } @else {
      <router-outlet />
    }
  `,
})
export class App {
  protected api = inject(Api);
  private router = inject(Router);

  logout() {
    this.api.logout().subscribe({
      next: () => this.router.navigate(['/login']),
      error: (e) => alert(errorText(e)),
    });
  }
}
