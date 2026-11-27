import { DatePipe } from '@angular/common';
import { Component, inject, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Api, errorText, ProcessSummary } from '../api';

@Component({
  selector: 'app-process-list',
  imports: [DatePipe, RouterLink],
  template: `
    <div class="page-head">
      <h1>Processes</h1>
      @if (api.canEdit()) {
        <a class="btn btn-primary" routerLink="/processes/new">New process</a>
      }
    </div>
    @if (error()) {
      <p class="error" role="alert">{{ error() }}</p>
    }
    <div class="card">
      <table class="table">
        <thead>
          <tr>
            <th>Name</th>
            <th>Last run</th>
            <th>Next run</th>
            <th><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          @for (p of processes(); track p.id) {
            <tr>
              <td>
                <a [routerLink]="['/processes', p.id]">{{ p.name }}</a>
              </td>
              <td>
                @if (p.lastRun; as lr) {
                  <a class="badge" [class]="'badge-' + lr.status" [routerLink]="['/runs', lr.id]">{{
                    lr.status
                  }}</a>
                  <span class="muted">{{ lr.startedAt | date: 'medium' }}</span>
                } @else {
                  <span class="muted">never</span>
                }
              </td>
              <td>
                @if (p.nextRun) {
                  {{ p.nextRun | date: 'medium' }}
                } @else {
                  <span class="muted">-</span>
                }
              </td>
              <td class="actions">
                <a class="btn btn-ghost btn-sm" [routerLink]="['/processes', p.id, 'runs']">Runs</a>
                @if (api.canEdit()) {
                  <button class="btn btn-danger btn-sm" (click)="remove(p)">Delete</button>
                }
              </td>
            </tr>
          } @empty {
            <tr>
              <td colspan="4" class="empty">No processes yet.</td>
            </tr>
          }
        </tbody>
      </table>
    </div>
  `,
})
export class ProcessList implements OnInit {
  protected api = inject(Api);
  processes = signal<ProcessSummary[]>([]);
  error = signal('');

  ngOnInit() {
    this.load();
  }

  load() {
    this.api.processes().subscribe({
      next: (p) => this.processes.set(p),
      error: (e) => this.error.set(errorText(e)),
    });
  }

  remove(p: ProcessSummary) {
    if (!confirm(`Delete process "${p.name}"?`)) return;
    this.api.deleteProcess(p.id).subscribe({
      next: () => this.load(),
      error: (e) => this.error.set(errorText(e)),
    });
  }
}
