// Colour of each element type by category, used by the canvas renderer (runner-renderer.ts), the palette and
// context pad (runner-module.ts) and the editor's legend. Fills are pastel, so black labels keep a contrast of 15:1
// or more; strokes keep 3:1 or more against white, the palette's background.
import { RunnerType } from './runner-types';

export interface ElementStyle {
  /** Legend name. */
  label: string;
  /** Outline and icons on the canvas, the icon in the palette. */
  stroke: string;
  /** Fill at the top of the gradient, and of the small fills inside a shape (the envelope, the gear). */
  top: string;
  /** Fill at the bottom of the gradient. */
  bottom: string;
}

export const STYLES = {
  start: { label: 'Start', stroke: '#2f8a57', top: '#f2fbf5', bottom: '#d9f1e2' },
  stop: { label: 'Stop', stroke: '#c2412f', top: '#fef4f2', bottom: '#fadcd7' },
  decision: { label: 'Decisions', stroke: '#b26b00', top: '#fffaf0', bottom: '#fbeccb' },
  data: { label: 'Data & logic', stroke: '#2f6db3', top: '#f3f8fd', bottom: '#dbe8f7' },
  integration: { label: 'Integration', stroke: '#1f7f80', top: '#f1fafa', bottom: '#d4eeee' },
  ai: { label: 'AI', stroke: '#8a4bbf', top: '#faf5fe', bottom: '#ece0f7' },
  process: { label: 'Processes', stroke: '#4b55c3', top: '#f5f6fe', bottom: '#e0e3f8' },
  script: { label: 'Scripts (admin)', stroke: '#c25a1c', top: '#fff6ef', bottom: '#fbe2cf' },
} satisfies Record<string, ElementStyle>;

export type StyleKey = keyof typeof STYLES;

const STYLE_OF: Record<RunnerType, StyleKey> = {
  start: 'start',
  timer_start: 'start',
  webhook_start: 'start',
  stop: 'stop',
  if: 'decision',
  else: 'decision',
  switch: 'decision',
  set_data: 'data',
  transform: 'data',
  wait: 'data',
  http_request: 'integration',
  send_mail: 'integration',
  receive_mail: 'integration',
  ai_prompt: 'ai',
  call_process: 'process',
  for_each: 'process',
  run_bash_ps: 'script',
};

export function styleKeyOf(type: RunnerType): StyleKey {
  return STYLE_OF[type];
}

/** Palette and context-pad entry markup: diagram-js's default entry, tinted with the type's stroke. */
export function entryHtml(type: RunnerType): string {
  return `<div class="entry" draggable="true" style="color: ${STYLES[STYLE_OF[type]].stroke}"></div>`;
}
