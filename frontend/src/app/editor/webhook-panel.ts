import { Component, inject, input, model, output } from '@angular/core';
import { firstValueFrom } from 'rxjs';
import { Api, errorText } from '../api';

/**
 * The URL part of the Webhook card in the process settings. Errors and notes go to the editor's toolbar;
 * url is two-way so a created URL survives the card being closed: the server cannot show it again.
 */
@Component({
  selector: 'app-webhook-panel',
  template: `
    <p class="hint io-hint">
      @if (processId() === 'new') {
        Save the process first to create its URL.
      } @else if (hasWebhook()) {
        This process has a URL. A new URL replaces it: the old one stops working.
      } @else {
        This process has no URL yet.
      }
    </p>
    @if (api.canEdit()) {
      <div class="row io-add">
        <button
          class="btn btn-secondary btn-sm"
          (click)="create()"
          [disabled]="busy() || processId() === 'new'"
        >
          {{ hasWebhook() ? 'New URL' : 'Create URL' }}
        </button>
        @if (hasWebhook()) {
          <button class="btn btn-ghost btn-sm" (click)="remove()" [disabled]="busy()">
            Remove URL
          </button>
        }
      </div>
    }
    @if (url(); as u) {
      <div class="row io-add">
        <input readonly aria-label="Webhook URL" [value]="u" />
        <button class="btn btn-secondary btn-sm" (click)="copy(u)">Copy</button>
      </div>
      <p class="hint io-hint" role="status">Shown only once.</p>
    }
  `,
})
export class WebhookPanel {
  protected api = inject(Api);
  /** The saved process id; "new" before the first save. */
  readonly processId = input.required<string>();
  /** Whether the saved process has a webhook URL. */
  readonly hasWebhook = model(false);
  /** The webhook URL just created, '' when none was created on this page. */
  readonly url = model('');
  /** Shared with the editor: its save and this panel's requests block each other. */
  readonly busy = model(false);
  /** An error text for the editor's toolbar; '' clears it. */
  readonly failed = output<string>();
  /** A note for the editor's toolbar. */
  readonly notice = output<string>();

  /** Creates the webhook URL, or replaces it, and shows it. */
  protected async create() {
    this.failed.emit('');
    this.busy.set(true);
    try {
      const { path } = await firstValueFrom(this.api.createWebhook(this.processId()));
      this.url.set(location.origin + path);
      this.hasWebhook.set(true);
    } catch (e) {
      this.failed.emit('Could not create the webhook URL: ' + errorText(e));
    } finally {
      this.busy.set(false);
    }
  }

  protected async remove() {
    this.failed.emit('');
    this.busy.set(true);
    try {
      await firstValueFrom(this.api.deleteWebhook(this.processId()));
      this.url.set('');
      this.hasWebhook.set(false);
    } catch (e) {
      this.failed.emit('Could not remove the webhook URL: ' + errorText(e));
    } finally {
      this.busy.set(false);
    }
  }

  protected async copy(url: string) {
    try {
      // Not there on a plain-HTTP page that is not localhost.
      await navigator.clipboard.writeText(url);
      this.notice.emit('URL copied.');
    } catch {
      this.failed.emit('Could not copy: select the URL and copy it.');
    }
  }
}
