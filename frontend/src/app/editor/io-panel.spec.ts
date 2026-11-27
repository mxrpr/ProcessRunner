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

  it('offers the calc source and explains the implicit outputs only for Set data', () => {
    const { el, emitted, field } = create('set_data', {
      in: [{ name: 'total', source: 'calc', value: '${a} * 2' }],
      out: [],
    });
    const source = field('total: source') as unknown as HTMLSelectElement;
    expect(source.value).toBe('calc');
    expect(el.textContent).toContain('each row is saved to the data key of its name');
    expect(el.querySelector('[aria-label="New output name"]')).toBeNull();
    source.value = 'text';
    source.dispatchEvent(new Event('change'));
    expect(emitted).toEqual([{ in: [{ name: 'total', source: 'text', value: '' }], out: [] }]);

    const mail = create('send_mail', { in: [], out: [] });
    const options = [...(mail.field('To: source') as unknown as HTMLSelectElement).options];
    expect(options.map((o) => o.value)).toEqual(['text', 'data']);
  });

  it('adds json: and header: outputs for HTTP and rejects a duplicate', () => {
    const { f, el, emitted, button, field } = create('http_request', {
      in: [],
      out: [{ name: 'json:a.0', key: 'x' }],
    });
    field('New output name').value = 'items.0.id';
    button('Add output').click();
    const kind = field('New output kind') as unknown as HTMLSelectElement;
    kind.value = 'header:';
    kind.dispatchEvent(new Event('change'));
    field('New output name').value = 'ETag';
    button('Add output').click();
    expect(emitted).toEqual([
      {
        in: [],
        out: [
          { name: 'json:a.0', key: 'x' },
          { name: 'json:items.0.id', key: 'items.0.id' },
        ],
      },
      {
        in: [],
        out: [
          { name: 'json:a.0', key: 'x' },
          { name: 'header:ETag', key: 'ETag' },
        ],
      },
    ]);
    kind.value = 'json:';
    kind.dispatchEvent(new Event('change'));
    field('New output name').value = 'a.0';
    button('Add output').click();
    f.detectChanges();
    expect(el.textContent).toContain('Output "a.0" exists already.');
  });

  it('adds callee-key and collect: outputs for for_each', () => {
    const { emitted, button, field } = create('for_each', { in: [], out: [] });
    const kind = field('New output kind') as unknown as HTMLSelectElement;
    expect([...kind.options].map((o) => o.textContent?.trim())).toEqual(['callee key', 'collect:']);
    field('New output name').value = 'y';
    button('Add output').click();
    kind.value = 'collect:';
    kind.dispatchEvent(new Event('change'));
    field('New output name').value = 'y';
    button('Add output').click();
    expect(emitted).toEqual([
      { in: [], out: [{ name: 'y', key: 'y' }] },
      { in: [], out: [{ name: 'collect:y', key: 'y' }] },
    ]);
  });
});
