import { TestBed } from '@angular/core/testing';
import { IoPanel } from './io-panel';
import { Io } from './runner-io';
import { RUNNER_TYPES } from './runner-types';

describe('IoPanel', () => {
  const create = (type: string, io: Io) => {
    const f = TestBed.createComponent(IoPanel);
    f.componentRef.setInput(
      'def',
      RUNNER_TYPES.find((t) => t.type === type)!,
    );
    f.componentRef.setInput('io', io);
    const emitted: Io[] = [];
    f.componentInstance.changed.subscribe((v) => emitted.push(v));
    f.detectChanges();
    const el = f.nativeElement as HTMLElement;
    const button = (label: string) =>
      [...el.querySelectorAll('button')].find((b) => b.textContent?.trim() === label)!;
    const field = (label: string) =>
      el.querySelector(`[aria-label="${label}"]`) as HTMLInputElement;
    return { f, el, emitted, button, field };
  };

  it('adds a valid user-named input and rejects a bad or duplicate one', () => {
    const io: Io = { in: [{ name: 'script', source: 'text', value: 'echo' }], out: [] };
    const { f, el, emitted, button, field } = create('run_bash_ps', io);
    field('New input name').value = 'a b';
    button('Add input').click();
    f.detectChanges();
    expect(el.textContent).toContain('"a b" is not a valid name');
    field('New input name').value = 'script';
    button('Add input').click();
    f.detectChanges();
    expect(el.textContent).toContain('Input "script" exists already.');
    field('New input name').value = ' dir ';
    button('Add input').click();
    expect(emitted).toEqual([
      { in: [...io.in, { name: 'dir', source: 'text', value: '' }], out: [] },
    ]);
  });

  it('toggles kv:* and adds kv:<name> outputs saved under their own name', () => {
    const { emitted, button, field, el } = create('ai_prompt', {
      in: [],
      out: [{ name: 'reply', key: 'r' }],
    });
    const all = el.querySelector('input[type=checkbox]') as HTMLInputElement;
    all.checked = true;
    all.dispatchEvent(new Event('change'));
    field('New output name').value = 'r';
    button('Add key=value output').click();
    expect(emitted).toEqual([
      {
        in: [],
        out: [
          { name: 'reply', key: 'r' },
          { name: 'kv:*', key: '*' },
        ],
      },
      // "r" is taken by reply, so the new line is not saved until mapped.
      {
        in: [],
        out: [
          { name: 'reply', key: 'r' },
          { name: 'kv:r', key: '' },
        ],
      },
    ]);
  });

  it('switches an input to a data key, starting empty', () => {
    const { emitted, field } = create('send_mail', {
      in: [{ name: 'to', source: 'text', value: 'a@b.c' }],
      out: [],
    });
    const source = field('To: source') as unknown as HTMLSelectElement;
    source.value = 'data';
    source.dispatchEvent(new Event('change'));
    expect(emitted).toEqual([{ in: [{ name: 'to', source: 'data', value: '' }], out: [] }]);
  });
});
