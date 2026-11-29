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
    const source = field('Recipient address (To): where the value comes from') as unknown as HTMLSelectElement;
    source.value = 'data';
    source.dispatchEvent(new Event('change'));
    expect(emitted).toEqual([{ in: [{ name: 'to', source: 'data', value: '' }], out: [] }]);
  });

  it('shows Set data rows as values to set, without an Outputs card', () => {
    const { el, emitted, button, field } = create('set_data', {
      in: [{ name: 'total', source: 'calc', value: '${a} * 2' }],
      out: [],
    });
    const titles = [...el.querySelectorAll('summary')].map((s) => s.textContent?.trim());
    expect(titles).toEqual(['Values to set']);
    expect(el.textContent).toContain('Data key · Kind · Value');
    expect(el.textContent).toContain('a row can use values set above it');
    const source = field('total: where the value comes from') as unknown as HTMLSelectElement;
    expect(source.value).toBe('calc');
    expect([...source.options].map((o) => [o.value, o.textContent?.trim()])).toEqual([
      ['text', 'Fixed value'],
      ['data', 'Copy of data key'],
      ['calc', 'Calculation'],
    ]);
    expect(field('New input name').placeholder).toBe('data key to set');
    expect(button('Add input')).toBeUndefined();
    field('New input name').value = 'vat';
    button('Add value').click();
    source.value = 'text';
    source.dispatchEvent(new Event('change'));
    expect(emitted).toEqual([
      {
        in: [
          { name: 'total', source: 'calc', value: '${a} * 2' },
          { name: 'vat', source: 'text', value: '' },
        ],
        out: [],
      },
      { in: [{ name: 'total', source: 'text', value: '' }], out: [] },
    ]);
  });

  it('keeps Inputs and Outputs and the text and data key sources for other elements', () => {
    const { el, field } = create('send_mail', { in: [], out: [] });
    const titles = [...el.querySelectorAll('summary')].map((s) => s.textContent?.trim());
    expect(titles).toEqual(['Inputs', 'Outputs']);
    expect(el.textContent).not.toContain('Data key · Kind · Value');
    const options = [...(field('Recipient address (To): where the value comes from') as unknown as HTMLSelectElement).options];
    expect(options.map((o) => [o.value, o.textContent?.trim()])).toEqual([
      ['text', 'Fixed text'],
      ['data', 'From data key'],
    ]);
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

  it('offers body, method and json:, header: and query: outputs for a webhook start, and no inputs', () => {
    const { el, emitted, button, field } = create('webhook_start', { in: [], out: [] });
    const titles = [...el.querySelectorAll('summary')].map((s) => s.textContent?.trim());
    expect(titles).toEqual(['Outputs']);
    expect(field('body: data key')).toBeTruthy();
    expect(field('method: data key')).toBeTruthy();
    const kind = field('New output kind') as unknown as HTMLSelectElement;
    expect([...kind.options].map((o) => o.value)).toEqual(['json:', 'header:', 'query:']);
    kind.value = 'query:';
    kind.dispatchEvent(new Event('change'));
    field('New output name').value = 'source';
    button('Add output').click();
    expect(emitted).toEqual([{ in: [], out: [{ name: 'query:source', key: 'source' }] }]);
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
  it('declares start parameters saved under their own name, with no Inputs card', () => {
    const { f, el, emitted, button, field } = create('timer_start', {
      in: [],
      out: [{ name: 'customer', key: 'customer' }],
    });
    const titles = [...el.querySelectorAll('summary')].map((s) => s.textContent?.trim());
    expect(titles).toEqual(['Parameters']);
    expect(field('New output name').placeholder).toBe('data key the process expects');
    field('New output name').value = 'customer';
    button('Add parameter').click();
    f.detectChanges();
    expect(el.textContent).toContain('Output "customer" exists already.');
    field('New output name').value = 'id';
    button('Add parameter').click();
    expect(emitted).toEqual([
      {
        in: [],
        out: [
          { name: 'customer', key: 'customer' },
          { name: 'id', key: 'id' },
        ],
      },
    ]);
  });

  it('declares stop return values as data keys, with no Outputs card', () => {
    const { el, emitted, button, field } = create('stop', { in: [], out: [] });
    const titles = [...el.querySelectorAll('summary')].map((s) => s.textContent?.trim());
    expect(titles).toEqual(['Return values']);
    field('New input name').value = 'total';
    button('Add return value').click();
    expect(emitted).toEqual([{ in: [{ name: 'total', source: 'data', value: 'total' }], out: [] }]);
  });

  it('suggests the parameters and return values of the called process that are not used yet', () => {
    const f = TestBed.createComponent(IoPanel);
    f.componentRef.setInput(
      'def',
      RUNNER_TYPES.find((t) => t.type === 'call_process')!,
    );
    f.componentRef.setInput('io', { in: [{ name: 'a', source: 'data', value: 'x' }], out: [] });
    f.componentRef.setInput('suggestIn', ['a', 'b']);
    f.componentRef.setInput('suggestOut', ['r1', 'r2']);
    f.detectChanges();
    const el = f.nativeElement as HTMLElement;
    const options = (list: string) =>
      [...el.querySelectorAll(`#${list} option`)].map((o) => (o as HTMLOptionElement).value);
    expect(el.querySelector('[aria-label="New input name"]')?.getAttribute('list')).toBe(
      'io-new-in',
    );
    expect(options('io-new-in')).toEqual(['b']);
    expect(options('io-new-out')).toEqual(['r1', 'r2']);
  });
});
