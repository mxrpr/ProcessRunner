import { TestBed } from '@angular/core/testing';
import { IoMapper } from './io-mapper';
import { Io } from './runner-io';
import { RUNNER_TYPES } from './runner-types';

describe('IoMapper', () => {
  beforeAll(() => {
    // jsdom has <dialog> without its methods.
    const proto = HTMLDialogElement.prototype;
    proto.showModal ??= function (this: HTMLDialogElement) {
      this.open = true;
    };
    proto.close ??= function (this: HTMLDialogElement) {
      this.open = false;
      this.dispatchEvent(new Event('close'));
    };
  });

  const create = (type: string, io: Io, keys = ['email', 'name'], disabled = false) => {
    const f = TestBed.createComponent(IoMapper);
    f.componentRef.setInput(
      'def',
      RUNNER_TYPES.find((t) => t.type === type)!,
    );
    f.componentRef.setInput('io', io);
    f.componentRef.setInput('keys', keys);
    f.componentRef.setInput('disabled', disabled);
    const emitted: Io[] = [];
    f.componentInstance.changed.subscribe((v) => emitted.push(v));
    f.detectChanges();
    const el = f.nativeElement as HTMLElement;
    const named = (label: string) => el.querySelector(`[aria-label="${label}"]`) as HTMLElement;
    const click = (label: string) => {
      named(label).click();
      f.detectChanges();
    };
    const button = (text: string) =>
      [...el.querySelectorAll('button')].find((b) => b.textContent?.trim() === text)!;
    button('Open large view').click();
    f.detectChanges();
    return { f, el, emitted, named, click, button };
  };
  const row = (button: HTMLElement) => button.closest('[data-row]') as HTMLElement;

  it('connects an input by selecting it and then a data key', () => {
    const { emitted, named, click } = create('send_mail', {
      in: [{ name: 'to', source: 'text', value: 'a@b.c' }],
      out: [],
    });
    expect(named('Input Recipient address (To)').getAttribute('aria-pressed')).toBe('false');
    click('Input Recipient address (To)');
    expect(named('Input Recipient address (To)').getAttribute('aria-pressed')).toBe('true');
    click('Data key email');
    expect(emitted).toEqual([{ in: [{ name: 'to', source: 'data', value: 'email' }], out: [] }]);
    expect(named('Input Recipient address (To)').getAttribute('aria-pressed')).toBe('false');
  });

  it('does nothing on a data key while no port is selected', () => {
    const { emitted, click } = create('send_mail', { in: [], out: [] });
    click('Data key email');
    expect(emitted).toEqual([]);
  });

  it('connects a fixed and a named output to their data keys', () => {
    const io: Io = {
      in: [],
      out: [
        { name: 'reply', key: '' },
        { name: 'kv:x', key: '' },
      ],
    };
    const { emitted, click } = create('ai_prompt', io);
    click('Output line x=…');
    click('Data key name');
    click('Output reply');
    click('Data key email');
    expect(emitted).toEqual([
      {
        in: [],
        out: [
          { name: 'reply', key: '' },
          { name: 'kv:x', key: 'name' },
        ],
      },
      {
        in: [],
        out: [
          { name: 'kv:x', key: '' },
          { name: 'reply', key: 'email' },
        ],
      },
    ]);
  });

  it('draws a line per mapping and disconnects an input and an output', () => {
    const { el, emitted, click } = create('send_mail', {
      in: [
        { name: 'to', source: 'data', value: 'email' },
        { name: 'subject', source: 'text', value: 'Hello' },
      ],
      out: [{ name: 'status', key: 'name' }],
    });
    const lines = [...el.querySelectorAll('svg path[marker-end]')];
    expect(lines.map((l) => l.getAttribute('marker-end'))).toEqual([
      'url(#mapper-arrow-in)',
      'url(#mapper-arrow-out)',
    ]);
    expect(el.textContent).toContain('“Hello”');
    expect(el.querySelector('[aria-label="Disconnect Mail subject"]')).toBeNull();
    click('Disconnect Recipient address (To)');
    click('Disconnect status');
    expect(emitted).toEqual([
      {
        in: [{ name: 'subject', source: 'text', value: 'Hello' }],
        out: [{ name: 'status', key: 'name' }],
      },
      {
        in: [
          { name: 'to', source: 'data', value: 'email' },
          { name: 'subject', source: 'text', value: 'Hello' },
        ],
        out: [],
      },
    ]);
  });

  it('connects by dragging a key onto a port and a port onto a key', () => {
    const { emitted, named } = create('send_mail', { in: [], out: [] });
    const drag = (from: HTMLElement, to: HTMLElement) => {
      row(from).dispatchEvent(new Event('dragstart'));
      const over = new Event('dragover', { cancelable: true });
      row(to).dispatchEvent(over);
      expect(over.defaultPrevented).toBe(true);
      row(to).dispatchEvent(new Event('drop', { cancelable: true }));
    };
    drag(named('Data key email'), named('Input Recipient address (To)'));
    drag(named('Output status'), named('Data key name'));
    expect(emitted).toEqual([
      { in: [{ name: 'to', source: 'data', value: 'email' }], out: [] },
      { in: [], out: [{ name: 'status', key: 'name' }] },
    ]);
  });

  it('refuses a drop of a key on a key', () => {
    const { emitted, named } = create('send_mail', { in: [], out: [] });
    row(named('Data key email')).dispatchEvent(new Event('dragstart'));
    const over = new Event('dragover', { cancelable: true });
    row(named('Data key name')).dispatchEvent(over);
    row(named('Data key name')).dispatchEvent(new Event('drop', { cancelable: true }));
    expect(over.defaultPrevented).toBe(false);
    expect(emitted).toEqual([]);
  });

  it('lists keys the io uses but the data lacks as new, and adds a valid new key', () => {
    const { f, el, emitted, named, click, button } = create('send_mail', {
      in: [{ name: 'to', source: 'data', value: 'ghost' }],
      out: [],
    });
    expect(row(named('Data key ghost')).textContent).toContain('new');
    expect(row(named('Data key email')).textContent).not.toContain('new');
    const field = named('New data key') as HTMLInputElement;
    field.value = 'a b';
    button('Add key').click();
    f.detectChanges();
    expect(el.querySelector('[role=alert]')?.textContent).toContain('"a b" is not a valid name');
    field.value = 'email';
    button('Add key').click();
    f.detectChanges();
    expect(el.querySelector('[role=alert]')?.textContent).toContain(
      'Data key "email" exists already.',
    );
    field.value = ' fresh ';
    button('Add key').click();
    f.detectChanges();
    expect(el.querySelector('[role=alert]')).toBeNull();
    click('Output status');
    click('Data key fresh');
    expect(emitted).toEqual([
      {
        in: [{ name: 'to', source: 'data', value: 'ghost' }],
        out: [{ name: 'status', key: 'fresh' }],
      },
    ]);
  });

  it('shows a raw input as its text only, and no outputs for Set data', () => {
    const bash = create('run_bash_ps', {
      in: [{ name: 'script', source: 'text', value: 'echo' }],
      out: [],
    });
    expect(bash.named('Input Script text')).toBeNull();
    expect(bash.el.textContent).toContain('“echo”');
    const set = create('set_data', { in: [{ name: 'x', source: 'text', value: '1' }], out: [] });
    expect(set.named('Input x')).not.toBeNull();
    expect(set.el.textContent).not.toContain('Outputs');
  });

  it('shows the mapping read-only when disabled', () => {
    const { el, named } = create(
      'send_mail',
      {
        in: [{ name: 'to', source: 'data', value: 'email' }],
        out: [{ name: 'status', key: 'name' }],
      },
      ['email', 'name'],
      true,
    );
    expect(el.querySelectorAll('svg path[marker-end]').length).toBe(2);
    expect(named('Input Recipient address (To)')).toBeNull();
    expect(named('Data key email')).toBeNull();
    expect(named('Disconnect Recipient address (To)')).toBeNull();
    expect(named('New data key')).toBeNull();
    expect(el.querySelector('[draggable=true]')).toBeNull();
    const buttons = [...el.querySelectorAll('dialog button')].map((b) =>
      b.getAttribute('aria-label'),
    );
    expect(buttons).toEqual(['Close']);
  });

  it('closes with the Close button and starts clean on the next open', () => {
    const { f, el, named, click, button } = create('send_mail', { in: [], out: [] });
    click('Input Recipient address (To)');
    click('Close');
    expect(el.querySelector('dialog')?.open).toBe(false);
    expect(named('Input Recipient address (To)')).toBeNull();
    button('Open large view').click();
    f.detectChanges();
    expect(named('Input Recipient address (To)').getAttribute('aria-pressed')).toBe('false');
  });

  it('opens from outside through open, without its button, and reports the close', () => {
    const f = TestBed.createComponent(IoMapper);
    f.componentRef.setInput(
      'def',
      RUNNER_TYPES.find((t) => t.type === 'wait')!,
    );
    f.componentRef.setInput('io', { in: [], out: [] });
    const reported: boolean[] = [];
    f.componentInstance.open.subscribe((v) => reported.push(v));
    f.detectChanges();
    const dialog = (f.nativeElement as HTMLElement).querySelector('dialog')!;
    expect(dialog.open).toBe(false);
    f.componentRef.setInput('open', true);
    f.detectChanges();
    expect(dialog.open).toBe(true);
    expect(
      dialog.querySelector('[aria-label="Input Seconds to wait (max 3600; set this or Until)"]'),
    ).not.toBeNull();
    dialog.close();
    expect(reported).toEqual([false]);
    expect(f.componentInstance.open()).toBe(false);
  });

  it('maps start parameters as outputs and stop return values as inputs', () => {
    const start = create('start', { in: [], out: [{ name: 'customer', key: '' }] }, ['email']);
    start.click('Output customer →');
    start.click('Data key email');
    expect(start.emitted).toEqual([{ in: [], out: [{ name: 'customer', key: 'email' }] }]);
    const stop = create('stop', { in: [{ name: 'total', source: 'data', value: 'sum' }], out: [] });
    expect(row(stop.named('Input total')).textContent).toContain('sum');
    stop.click('Disconnect total');
    expect(stop.emitted).toEqual([{ in: [{ name: 'total', source: 'text', value: '' }], out: [] }]);
  });

  describe('inline', () => {
    const inline = (type: string, io: Io, disabled = false) => {
      const f = TestBed.createComponent(IoMapper);
      f.componentRef.setInput(
        'def',
        RUNNER_TYPES.find((t) => t.type === type)!,
      );
      f.componentRef.setInput('io', io);
      f.componentRef.setInput('keys', ['email', 'name']);
      f.componentRef.setInput('disabled', disabled);
      const emitted: Io[] = [];
      let asked = 0;
      f.componentInstance.changed.subscribe((v) => emitted.push(v));
      f.componentInstance.editValues.subscribe(() => asked++);
      f.detectChanges();
      const el = f.nativeElement as HTMLElement;
      // The text of each row without its select.
      const inlineRows = () =>
        [...el.querySelectorAll('.mapper-inline .mapper-row')].map((r) =>
          [...r.querySelectorAll(':scope > span')].map((x) => x.textContent?.trim()).join(' '),
        );
      const choose = (label: string, value: string) => {
        const select = el.querySelector(`select[aria-label="${label}"]`) as HTMLSelectElement;
        select.value = value;
        select.dispatchEvent(new Event('change'));
      };
      return { f, el, emitted, inlineRows, choose, asked: () => asked };
    };
    const mail: Io = {
      in: [
        { name: 'to', source: 'data', value: 'email' },
        { name: 'subject', source: 'text', value: 'Hello' },
      ],
      out: [{ name: 'status', key: 'name' }],
    };

    it('shows each port with its mapping as text, without opening the dialog', () => {
      const { el, inlineRows } = inline('send_mail', mail);
      expect(inlineRows()).toEqual([
        'Recipient address (To) ← email',
        'Mail subject = “Hello” (fixed text)',
        'Mail text (body) not set',
        'status ("sent" once sent) → name',
      ]);
      expect(el.querySelector('dialog')?.open).toBe(false);
      expect(el.querySelector('[aria-label="Data key email"]')).toBeNull();
    });

    it('connects and disconnects through the selects', () => {
      const { emitted, choose } = inline('send_mail', mail);
      choose('Mail text (body): read from', 'key:name');
      choose('status: save to', '');
      choose('Recipient address (To): read from', '');
      expect(emitted).toEqual([
        { in: [...mail.in, { name: 'body', source: 'data', value: 'name' }], out: mail.out },
        { in: mail.in, out: [] },
        { in: [{ name: 'subject', source: 'text', value: 'Hello' }], out: mail.out },
      ]);
    });

    it('asks for the text on "Fixed text…", disconnecting a data key first', () => {
      const { emitted, choose, asked } = inline('send_mail', mail);
      choose('Mail text (body): read from', 'text');
      expect(emitted).toEqual([]);
      expect(asked()).toBe(1);
      choose('Recipient address (To): read from', 'text');
      expect(emitted).toEqual([
        { in: [{ name: 'subject', source: 'text', value: 'Hello' }], out: mail.out },
      ]);
      expect(asked()).toBe(2);
    });

    it('shows text only for a script, a calculation as such, and no selects when disabled', () => {
      const bash = inline('run_bash_ps', {
        in: [{ name: 'script', source: 'text', value: 'echo' }],
        out: [],
      });
      expect(bash.el.querySelector('select[aria-label="Script text: read from"]')).toBeNull();
      expect(bash.el.querySelector('select[aria-label="stdout: save to"]')).not.toBeNull();
      const set = inline(
        'set_data',
        { in: [{ name: 'x', source: 'calc', value: '${a} * 2' }], out: [] },
        true,
      );
      expect(set.inlineRows()).toEqual(['x = ${a} * 2 (calculation)']);
      expect(set.el.querySelector('select')).toBeNull();
    });

    it('hides the inline rows while the large view is open', () => {
      const { f, el, inlineRows } = inline('send_mail', mail);
      [...el.querySelectorAll('button')]
        .find((b) => b.textContent?.trim() === 'Open large view')!
        .click();
      f.detectChanges();
      expect(el.querySelector('dialog')?.open).toBe(true);
      expect(inlineRows()).toEqual([]);
      expect(el.querySelector('[aria-label="Data key email"]')).not.toBeNull();
    });
  });
});
