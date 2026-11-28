import { Component, inject, input, OnInit, output, signal } from '@angular/core';
import { Api, errorText, ProcessVersion } from '../api';
import { relativeTime } from '../format';

/** The History tab: the versions of a saved process, newest (current) first. The editor shows a picked one. */
@Component({
  selector: 'app-history-panel',
  template: `
    <ul class="version-list">
      @for (v of versions(); track v.version) {
        <li>
          <button
            class="version"
            [class.viewing]="viewing() === v.version"
            [disabled]="disabled()"
            (click)="open.emit(v)"
          >
            <span>
              <strong>Version {{ v.version }}</strong>
              @if ($first) {
                <span class="badge">current</span>
              }
            </span>
            <span class="muted">{{ v.savedBy }} · {{ ago(v.savedAt) }}</span>
            @if (v.note) {
              <span>{{ v.note }}</span>
            }
          </button>
        </li>
      } @empty {
        <li class="empty">No versions loaded.</li>
      }
    </ul>
  `,
})
export class HistoryPanel implements OnInit {
  private api = inject(Api);
  readonly processId = input.required<string>();
  /** The version shown on the canvas, if any. */
  readonly viewing = input<number>();
  readonly disabled = input(false);
  /** A version was picked; the editor loads it into the modeler. */
  readonly open = output<ProcessVersion>();
  /** An error text for the editor's toolbar. */
  readonly failed = output<string>();
  versions = signal<ProcessVersion[]>([]);
  private loadedAt = 0;

  ngOnInit() {
    this.load();
  }

  /** Reads the list again; the editor calls it after a save. */
  load() {
    this.api.versions(this.processId()).subscribe({
      next: (list) => {
        this.loadedAt = Date.now();
        this.versions.set(list);
      },
      error: (e) => this.failed.emit('Could not load the versions: ' + errorText(e)),
    });
  }

  protected ago(iso: string): string {
    return relativeTime(iso, this.loadedAt);
  }
}
