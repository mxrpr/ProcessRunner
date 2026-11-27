// bpmn-moddle is the XML layer of bpmn-js (installed with it); the Modeler itself needs a real SVG canvas.
// @ts-expect-error: bpmn-moddle declares no types for its main entry; newModdle() types what is used.
import { BpmnModdle } from 'bpmn-moddle';
import runnerModdle from '../../assets/runner-moddle.json';
import {
  convertLegacy,
  createIo,
  Io,
  legacyIo,
  Moddle,
  ModdleElement,
  readIo,
  setFixedOutput,
  setInput,
  setOutputAt,
} from './runner-io';
import { RUNNER_TYPES, RunnerType } from './runner-types';

const def = (type: RunnerType) => RUNNER_TYPES.find((t) => t.type === type)!;

const wrap = (body: string) => `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:runner="http://bpmn-runner/schema/1.0" id="d">
<bpmn:process id="p">${body}</bpmn:process></bpmn:definitions>`;

const newModdle = () =>
  new BpmnModdle({ runner: runnerModdle }) as unknown as Moddle & {
    fromXML(xml: string): Promise<{ rootElement: any; warnings: unknown[] }>;
    toXML(el: unknown): Promise<{ xml: string }>;
  };

/** The flow elements of the single process, by id. */
const elements = (root: any): Record<string, ModdleElement> =>
  Object.fromEntries(root.rootElements[0].flowElements.map((e: ModdleElement) => [e['id'], e]));

describe('legacyIo', () => {
  const attrs = (m: Record<string, string>) => (a: string) => m[a];

  it('turns text attributes into text inputs and keeps what each element wrote', () => {
    expect(legacyIo(def('send_mail'), attrs({ to: 'a@b.c', subject: 'Hi ${x}' }))).toEqual({
      in: [
        { name: 'to', source: 'text', value: 'a@b.c' },
        { name: 'subject', source: 'text', value: 'Hi ${x}' },
      ],
      out: [{ name: 'status', key: 'mail_status' }],
    });
    expect(legacyIo(def('run_bash_ps'), attrs({ script: 'echo', outputVar: 'o' }))).toEqual({
      in: [{ name: 'script', source: 'text', value: 'echo' }],
      out: [
        { name: 'stdout', key: 'o' },
        { name: 'exitCode', key: 'o_exit' },
        { name: 'kv:*', key: '*' },
      ],
    });
    expect(legacyIo(def('run_bash_ps'), attrs({ script: 'echo' })).out).toEqual([
      { name: 'kv:*', key: '*' },
    ]);
    expect(legacyIo(def('ai_prompt'), attrs({ prompt: 'p', outputVar: 'r' }))).toEqual({
      in: [{ name: 'prompt', source: 'text', value: 'p' }],
      out: [
        { name: 'reply', key: 'r' },
        { name: 'kv:*', key: '*' },
      ],
    });
    expect(legacyIo(def('receive_mail'), attrs({ from: 'bob', outputVar: 'm' }))).toEqual({
      in: [{ name: 'from', source: 'text', value: 'bob' }],
      out: [
        { name: 'from', key: 'm_from' },
        { name: 'subject', key: 'm_subject' },
        { name: 'body', key: 'm_body' },
        { name: 'date', key: 'm_date' },
      ],
    });
    expect(legacyIo(def('if'), attrs({ condition: '${a} > 1' }))).toEqual({
      in: [{ name: 'condition', source: 'text', value: '${a} > 1' }],
      out: [],
    });
    expect(legacyIo(def('else'), attrs({}))).toEqual({ in: [], out: [] });
  });

  it('turns call_process mapping lists into data inputs and outputs', () => {
    expect(
      legacyIo(def('call_process'), attrs({ inputs: 'a=b, c', outputs: 'res=y, z=y' })),
    ).toEqual({
      in: [
        { name: 'a', source: 'data', value: 'b' },
        { name: 'c', source: 'data', value: 'c' },
      ],
      out: [
        { name: 'y', key: 'res' },
        { name: 'y', key: 'z' },
      ],
    });
  });
});

describe('runner:io in moddle', () => {
  const NEW = wrap(
    `<bpmn:sendTask id="m"><bpmn:extensionElements><runner:io>` +
      `<runner:in name="to" source="data" value="recipient" />` +
      `<runner:in name="body" source="text" value="line 1&#10;line &#34;2&#34; &#60;&amp;" />` +
      `<runner:out name="status" key="mail_status" />` +
      `</runner:io></bpmn:extensionElements></bpmn:sendTask>`,
  );
  const WANT: Io = {
    in: [
      { name: 'to', source: 'data', value: 'recipient' },
      { name: 'body', source: 'text', value: 'line 1\nline "2" <&' },
    ],
    out: [{ name: 'status', key: 'mail_status' }],
  };

  it('reads and writes back exactly', async () => {
    const moddle = newModdle();
    const { rootElement, warnings } = await moddle.fromXML(NEW);
    expect(warnings).toEqual([]);
    expect(readIo(elements(rootElement)['m'])).toEqual(WANT);
    const { xml } = await moddle.toXML(rootElement);
    const back = await moddle.fromXML(xml);
    expect(readIo(elements(back.rootElement)['m'])).toEqual(WANT);
  });

  it('writes a new io from createIo', async () => {
    const moddle = newModdle();
    const { rootElement } = await moddle.fromXML(NEW);
    const ext = elements(rootElement)['m'].extensionElements!;
    const io: Io = { in: [{ name: 'to', source: 'text', value: 'x@y.z' }], out: [] };
    ext.get('values').splice(0, 1, createIo(moddle, io));
    const { xml } = await moddle.toXML(rootElement);
    expect(xml).toContain(
      '<runner:io><runner:in name="to" source="text" value="x@y.z" /></runner:io>',
    );
    expect(readIo(elements((await moddle.fromXML(xml)).rootElement)['m'])).toEqual(io);
  });

  it('round-trips the HTTP and transform settings without warnings', async () => {
    const moddle = newModdle();
    const attrs =
      'runner:authSecret="tok" runner:authHeader="X-Api-Key" runner:authPrefix="token " ' +
      'runner:op="split" runner:arg="|" runner:arg2="1"';
    const { rootElement, warnings } = await moddle.fromXML(
      wrap(`<bpmn:serviceTask id="h" runner:kind="http" ${attrs} />`),
    );
    expect(warnings).toEqual([]);
    const { xml } = await moddle.toXML(rootElement);
    expect(xml).toContain(attrs);
    expect(elements(rootElement)['h'].get('runner:authPrefix')).toBe('token ');
  });

  it('is undefined without runner:io', async () => {
    const { rootElement } = await newModdle().fromXML(
      wrap('<bpmn:sendTask id="m" runner:to="a" />'),
    );
    expect(readIo(elements(rootElement)['m'])).toBeUndefined();
  });
});

describe('convertLegacy', () => {
  it('converts old attributes to runner:io on load and removes them', async () => {
    const moddle = newModdle();
    const { rootElement } = await moddle.fromXML(
      wrap(
        `<bpmn:scriptTask id="s" runner:shell="bash" runner:script="echo x=1" runner:outputVar="o" />` +
          `<bpmn:callActivity id="c" runner:process="p2" runner:inputs="x=n" runner:outputs="d=y" />` +
          `<bpmn:exclusiveGateway id="e" runner:kind="else" />` +
          `<bpmn:startEvent id="st" />` +
          // Already new: left alone, its old attribute is ignored (the new form wins).
          `<bpmn:sendTask id="m" runner:to="old"><bpmn:extensionElements><runner:io /></bpmn:extensionElements></bpmn:sendTask>`,
      ),
    );
    const els = elements(rootElement);
    convertLegacy(moddle, Object.values(els));
    const { xml } = await moddle.toXML(rootElement);
    const back = elements((await moddle.fromXML(xml)).rootElement);

    expect(readIo(back['s'])).toEqual({
      in: [{ name: 'script', source: 'text', value: 'echo x=1' }],
      out: [
        { name: 'stdout', key: 'o' },
        { name: 'exitCode', key: 'o_exit' },
        { name: 'kv:*', key: '*' },
      ],
    });
    expect(readIo(back['c'])).toEqual({
      in: [{ name: 'x', source: 'data', value: 'n' }],
      out: [{ name: 'y', key: 'd' }],
    });
    expect(readIo(back['m'])).toEqual({ in: [], out: [] });
    expect(back['e'].extensionElements).toBeUndefined();
    expect(back['st'].extensionElements).toBeUndefined();
    for (const old of ['script', 'outputVar', 'inputs', 'outputs'])
      expect(xml).not.toContain(`runner:${old}=`);
    expect(xml).toContain('runner:shell="bash"');
    expect(xml).toContain('runner:process="p2"');
    expect(xml).toContain('runner:to="old"');
  });

  it('converts an old send_mail body, which is undeclared (it clashes with bpmn:Expression#body)', async () => {
    const moddle = newModdle();
    // moddle warns about the unknown attribute and keeps it in $attrs, where the conversion reads it.
    const { rootElement } = await moddle.fromXML(
      wrap(`<bpmn:sendTask id="m" runner:to="a@b.c" runner:body="Hi \${n}" />`),
    );
    const els = elements(rootElement);
    convertLegacy(moddle, Object.values(els));
    const { xml } = await moddle.toXML(rootElement);
    expect(xml).not.toContain('runner:body=');
    expect(readIo(elements((await moddle.fromXML(xml)).rootElement)['m'])?.in).toEqual([
      { name: 'to', source: 'text', value: 'a@b.c' },
      { name: 'body', source: 'text', value: 'Hi ${n}' },
    ]);
  });
});

describe('io edits', () => {
  const io: Io = {
    in: [{ name: 'to', source: 'data', value: 'r' }],
    out: [
      { name: 'status', key: 's' },
      { name: 'kv:a', key: 'a' },
    ],
  };

  it('sets, adds and removes inputs', () => {
    const mail = def('send_mail');
    expect(setInput(mail, io, 'to', { value: 'r2' }).in).toEqual([
      { name: 'to', source: 'data', value: 'r2' },
    ]);
    expect(setInput(mail, io, 'subject', { value: 'Hi' }).in).toEqual([
      { name: 'to', source: 'data', value: 'r' },
      { name: 'subject', source: 'text', value: 'Hi' },
    ]);
    // An empty text is "not mapped"; an empty data key stays, for the save check to report.
    expect(setInput(mail, io, 'to', { source: 'text', value: '' }).in).toEqual([]);
    expect(setInput(mail, io, 'to', { value: '' }).in).toEqual([
      { name: 'to', source: 'data', value: '' },
    ]);
    // A user-named input keeps its row when empty.
    expect(setInput(def('run_bash_ps'), { in: [], out: [] }, 'x', { value: '' }).in).toEqual([
      { name: 'x', source: 'text', value: '' },
    ]);
  });

  it('saves and unsaves outputs', () => {
    expect(setFixedOutput(io, 'status', '').out).toEqual([{ name: 'kv:a', key: 'a' }]);
    expect(setFixedOutput(io, 'status', 's2').out).toEqual([
      { name: 'kv:a', key: 'a' },
      { name: 'status', key: 's2' },
    ]);
    expect(setOutputAt(io, 1, '').out).toEqual([
      { name: 'status', key: 's' },
      { name: 'kv:a', key: '' },
    ]);
  });
});
