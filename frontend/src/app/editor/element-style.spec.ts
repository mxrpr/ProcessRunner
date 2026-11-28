import { entryHtml, STYLES, styleKeyOf } from './element-style';
import { RUNNER_TYPES, RunnerType } from './runner-types';

describe('element styles', () => {
  it('puts every element type in its category', () => {
    const expected: Record<RunnerType, string> = {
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
    const actual = Object.fromEntries(RUNNER_TYPES.map((t) => [t.type, styleKeyOf(t.type)]));
    expect(actual).toEqual(expected);
  });

  it('has a distinct stroke per category, and a start and a stop colour for events', () => {
    const strokes = Object.values(STYLES).map((s) => s.stroke);
    expect(new Set(strokes).size).toBe(8);
    expect(STYLES.start.stroke).toBe('#2f8a57');
    expect(STYLES.stop.stroke).toBe('#c2412f');
  });

  it('tints the palette entry with the stroke of its category', () => {
    expect(entryHtml('wait')).toBe(
      '<div class="entry" draggable="true" style="color: #2f6db3"></div>',
    );
    expect(entryHtml('ai_prompt')).toContain('color: #8a4bbf');
  });
});
