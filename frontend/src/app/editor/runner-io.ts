// Parameter mapping of an element: <runner:io> in its bpmn:extensionElements (README "Parameters").
import { RunnerTypeDef, runnerTypeOf } from './runner-types';

/** source "data": value is a data key; "text": a literal with ${key} expansion. */
export interface IoIn {
  name: string;
  source: string;
  value: string;
}
/** Saves output name to data key key; '' is not saved. kv:<name> is one key=value line, kv:* all of them. */
export interface IoOut {
  name: string;
  key: string;
}
export interface Io {
  in: IoIn[];
  out: IoOut[];
}

/** Same rule as the backend's keyRe for data keys and user-named parameters. */
export const KEY_RE = /^[A-Za-z0-9_.-]{1,64}$/;

/** Old attributes that runner:io replaces; removed when an element is converted on load. */
export const LEGACY_ATTRS = [
  'condition',
  'to',
  'subject',
  'body',
  'script',
  'from',
  'system',
  'prompt',
  'outputVar',
  'inputs',
  'outputs',
];

/** The moddle surface used here; bpmn-js leaves moddle objects untyped. */
export interface ModdleElement {
  $type: string;
  $parent?: ModdleElement;
  extensionElements?: ModdleElement;
  [prop: string]: unknown;
  get(name: string): any;
  set(name: string, value: unknown): void;
}
export interface Moddle {
  create(type: string, props?: object): ModdleElement;
}

/** "dst=src, key" pairs of an old call_process runner:inputs/outputs list (validated by the backend on save). */
function parseMapping(list: string | undefined): [string, string][] {
  return (list ?? '')
    .split(',')
    .map((item) => item.split('=').map((s) => s.trim()))
    .filter(([dst]) => dst)
    .map(([dst, src]) => [dst, src || dst]);
}

/** Converts the old attributes of an element (read through get) into its io; the same rules as legacyIO in the backend. */
export function legacyIo(def: RunnerTypeDef, get: (attr: string) => string | undefined): Io {
  const io: Io = { in: [], out: [] };
  for (const p of def.inputs) {
    const value = get(p.name);
    if (value !== undefined) io.in.push({ name: p.name, source: 'text', value });
  }
  const out = (name: string, key: string) => io.out.push({ name, key });
  const v = get('outputVar') ?? '';
  switch (def.type) {
    case 'send_mail':
      out('status', 'mail_status');
      break;
    case 'run_bash_ps':
      if (v) {
        out('stdout', v);
        out('exitCode', v + '_exit');
      }
      out('kv:*', '*'); // scripts always wrote their key=value lines
      break;
    case 'ai_prompt':
      if (v) out('reply', v);
      out('kv:*', '*');
      break;
    case 'receive_mail':
      if (v) for (const f of ['from', 'subject', 'body', 'date']) out(f, v + '_' + f);
      break;
    case 'call_process':
      for (const [dst, src] of parseMapping(get('inputs')))
        io.in.push({ name: dst, source: 'data', value: src });
      for (const [dst, src] of parseMapping(get('outputs'))) out(src, dst);
      break;
  }
  return io;
}

/** The io of a business object, or undefined when it has no runner:io (an old or a foreign element). */
export function readIo(bo: ModdleElement): Io | undefined {
  const io = (bo.extensionElements?.get('values') as ModdleElement[] | undefined)?.find(
    (v) => v.$type === 'runner:Io',
  );
  if (!io) return undefined;
  return {
    in: (io.get('in') as ModdleElement[]).map((i) => ({
      name: i.get('name') ?? '',
      source: i.get('source') ?? '',
      value: i.get('value') ?? '',
    })),
    out: (io.get('out') as ModdleElement[]).map((o) => ({
      name: o.get('name') ?? '',
      key: o.get('key') ?? '',
    })),
  };
}

/** A new runner:Io moddle element holding io. */
export function createIo(moddle: Moddle, io: Io): ModdleElement {
  const el = moddle.create('runner:Io', {
    in: io.in.map((i) => moddle.create('runner:In', { ...i })),
    out: io.out.map((o) => moddle.create('runner:Out', { ...o })),
  });
  for (const child of [...el.get('in'), ...el.get('out')]) child.$parent = el;
  return el;
}

/**
 * Converts every element without runner:io in place, right after import, so it is saved in the new form:
 * io from the old attributes, which are removed. Not undoable on purpose (it is not a user edit).
 * An element whose old form maps nothing gets no io: both mean the same to the backend.
 */
export function convertLegacy(moddle: Moddle, elements: ModdleElement[]) {
  for (const bo of elements) {
    const def = runnerTypeOf(bo);
    if (!def || readIo(bo)) continue;
    const io = legacyIo(def, (a) => bo.get('runner:' + a));
    for (const a of LEGACY_ATTRS) bo.set('runner:' + a, undefined);
    if (!io.in.length && !io.out.length) continue;
    let ext = bo.extensionElements;
    if (!ext) {
      ext = moddle.create('bpmn:ExtensionElements');
      ext.$parent = bo;
      bo.extensionElements = ext;
    }
    const el = createIo(moddle, io);
    el.$parent = ext;
    ext.get('values').push(el);
  }
}

/** io with input name set to patch; a fixed input that is empty text is removed (= not mapped). */
export function setInput(def: RunnerTypeDef, io: Io, name: string, patch: Partial<IoIn>): Io {
  const old = io.in.find((i) => i.name === name);
  const next = { ...(old ?? { name, source: 'text', value: '' }), ...patch };
  const drop =
    def.inputs.some((p) => p.name === name) && next.source !== 'data' && next.value === '';
  const rest = io.in.filter((i) => i !== old);
  if (drop) return { ...io, in: rest };
  return { ...io, in: old ? io.in.map((i) => (i === old ? next : i)) : [...io.in, next] };
}

/** io with fixed output name saved to key; '' removes it (= not saved). */
export function setFixedOutput(io: Io, name: string, key: string): Io {
  const rest = io.out.filter((o) => o.name !== name);
  return { ...io, out: key ? [...rest, { name, key }] : rest };
}

/** io with the output at index saved to key (kv:<name> and call outputs keep their row when empty). */
export function setOutputAt(io: Io, index: number, key: string): Io {
  return { ...io, out: io.out.map((o, i) => (i === index ? { ...o, key } : o)) };
}
