import { Component, computed, input } from '@angular/core';
import { Data } from '../api';

/** The process data as a small read-only table floating in the top-right corner of the canvas. */
@Component({
  selector: 'app-data-overlay',
  template: `
    <details class="data-overlay" open>
      <summary>Process data</summary>
      @if (rows().length) {
        <div class="data-overlay-scroll">
          <table aria-label="Process data">
            <thead>
              <tr>
                <th>Name</th>
                <th>Value</th>
              </tr>
            </thead>
            <tbody>
              @for (r of rows(); track r[0]) {
                <tr>
                  <td [title]="r[0]">{{ r[0] }}</td>
                  <td [title]="r[1]">{{ r[1] }}</td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <p class="empty">No data yet.</p>
      }
    </details>
  `,
})
export class DataOverlay {
  readonly data = input.required<Data>();
  protected rows = computed(() =>
    Object.entries(this.data()).sort(([a], [b]) => a.localeCompare(b)),
  );
}
