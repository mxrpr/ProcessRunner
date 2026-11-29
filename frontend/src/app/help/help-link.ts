import { Component, input } from '@angular/core';
import { RouterLink } from '@angular/router';

/** The id of the Help page section of an element type ('comment' included). */
export function helpId(type: string): string {
  return 'el-' + type;
}

/** A round "?" that opens the Help page at an element type's section, or at "How the editor works" without one.
 * A new browser tab, so unsaved edits in the editor are not lost. */
@Component({
  selector: 'app-help-link',
  imports: [RouterLink],
  template: `<a
    class="help-link"
    routerLink="/help"
    [fragment]="type() ? helpId(type()!) : 'editor'"
    target="_blank"
    rel="noopener"
    [attr.aria-label]="'Help for ' + title()"
    >?</a
  >`,
})
export class HelpLink {
  readonly type = input<string>();
  readonly title = input.required<string>();
  protected helpId = helpId;
}
