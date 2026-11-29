// Which data keys each element reads and writes (README "Parameters"): one source for the badges and the
// data-flow lines on the canvas (io-badges.ts), the read-only switch mapping and the call suggestions.
import { Io, IoIn, ModdleElement, readIo } from './runner-io';
import { RunnerTypeDef, runnerTypeOf } from './runner-types';
import { branches } from './switch-flow';

/** ${key} in a text, a calculation or a condition: the pattern of varRe in the backend (cond.go). */
const REF_RE = /\$\{([^}]*)\}/g;

/** Items shown in a badge line or a line label before "+N". */
const MAX_ITEMS = 4;

export interface DataUse {
  reads: string[];
  writes: string[];
}

/** The data keys ${key} in text refers to, each once, in order. */
export function refs(text: string): string[] {
  return unique([...text.matchAll(REF_RE)].map((m) => m[1]));
}

function unique(list: string[]): string[] {
  return [...new Set(list.filter((k) => k))];
}

/** The keys input i reads: its data key, or the ${key} refs of its text; a script is passed on as written. */
function inputReads(def: RunnerTypeDef, i: IoIn): string[] {
  if (i.source === 'data') return [i.value];
  const raw = def.inputs.find((p) => p.name === i.name)?.raw;
  return raw && i.name !== 'condition' ? [] : refs(i.value);
}

/**
 * The data keys an element reads (data inputs, ${key} in texts, calculations and conditions, a switch's branch
 * conditions, a stop's return values) and writes (mapped outputs, set_data rows, a start's parameters). kv:*
 * writes keys only known at run time, so it adds none.
 */
export function dataUse(bo: ModdleElement): DataUse {
  const def = runnerTypeOf(bo);
  if (!def) return { reads: [], writes: [] };
  const io = readIo(bo) ?? { in: [], out: [] };
  const reads = io.in.flatMap((i) => inputReads(def, i));
  if (def.type === 'switch') reads.push(...branches(bo).flatMap((b) => refs(b.condition)));
  const writes = io.out.map((o) => o.key).filter((k) => k !== '*');
  if (def.assign) writes.push(...io.in.map((i) => i.name));
  return { reads: unique(reads), writes: unique(writes) };
}

/** The first MAX_ITEMS items, then "+N" for the rest. */
export function shortList(items: string[]): string {
  const more = items.length > MAX_ITEMS ? ` +${items.length - MAX_ITEMS}` : '';
  return items.slice(0, MAX_ITEMS).join(', ') + more;
}

/** The badge under an element: "in: …" and "out: …", each left out when empty. */
export function badgeLines(bo: ModdleElement): string[] {
  const def = runnerTypeOf(bo);
  if (!def) return [];
  const io: Io = readIo(bo) ?? { in: [], out: [] };
  const use = dataUse(bo);
  // A gateway and set_data are shown by the keys: their inputs are a condition or the keys they set.
  const byKeys = !!def.assign || def.type === 'if' || def.type === 'else' || def.type === 'switch';
  const ins = byKeys ? use.reads : io.in.map((i) => inLabel(def, i));
  const outs = def.assign
    ? use.writes
    : io.out.filter((o) => o.key).map((o) => arrow(o.name, '→', o.key));
  return [
    ins.length ? 'in: ' + shortList(ins) : '',
    outs.length ? 'out: ' + shortList(outs) : '',
  ].filter((l) => l);
}

function inLabel(def: RunnerTypeDef, i: IoIn): string {
  if (i.source === 'data') return arrow(i.name, '←', i.value);
  const keys = inputReads(def, i);
  return keys.length ? `${i.name} ← ${keys.map((k) => '${' + k + '}').join(' ')}` : i.name;
}

/** "name → key", or just the name when both are the same. */
function arrow(name: string, sign: string, key: string): string {
  if (name === 'kv:*') return 'all key=value lines';
  return name === key ? name : `${name} ${sign} ${key}`;
}

export interface DataEdge {
  from: string;
  to: string;
  keys: string[];
}

/** One edge per pair of different elements where from writes a key that to reads, with all such keys, sorted. */
export function dataEdges(uses: { id: string; use: DataUse }[]): DataEdge[] {
  const readers = new Map<string, string[]>();
  for (const u of uses)
    for (const k of u.use.reads) readers.set(k, [...(readers.get(k) ?? []), u.id]);
  const edges = new Map<string, DataEdge>();
  for (const w of uses) {
    for (const key of w.use.writes) {
      for (const to of readers.get(key) ?? []) {
        if (to === w.id) continue;
        const id = w.id + '\n' + to;
        const e = edges.get(id) ?? { from: w.id, to, keys: [] };
        if (!e.keys.includes(key)) e.keys.push(key);
        edges.set(id, e);
      }
    }
  }
  return [...edges.values()].map((e) => ({ ...e, keys: e.keys.sort() }));
}

export interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** A curved path from the border of a to the border of b, bent to the left so that a line back takes the other
 * side, and the point for its label (the middle of the curve). */
export function flowPath(a: Box, b: Box): { d: string; x: number; y: number } {
  const p1 = border(a, center(b));
  const p2 = border(b, center(a));
  const cx = (p1.x + p2.x) / 2 + (p2.y - p1.y) * 0.2;
  const cy = (p1.y + p2.y) / 2 - (p2.x - p1.x) * 0.2;
  const r = Math.round;
  return {
    d: `M${r(p1.x)} ${r(p1.y)}Q${r(cx)} ${r(cy)} ${r(p2.x)} ${r(p2.y)}`,
    x: r((p1.x + 2 * cx + p2.x) / 4),
    y: r((p1.y + 2 * cy + p2.y) / 4),
  };
}

function center(b: Box) {
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
}

/** Where the line from the centre of box toward p leaves the box. */
function border(box: Box, p: { x: number; y: number }) {
  const c = center(box);
  const dx = p.x - c.x;
  const dy = p.y - c.y;
  if (!dx && !dy) return c;
  const t = Math.min(box.width / 2 / Math.abs(dx), box.height / 2 / Math.abs(dy));
  return { x: c.x + dx * t, y: c.y + dy * t };
}

export interface Contract {
  /** Data keys the process expects: the keys of its start event's outputs. */
  params: string[];
  /** Data keys it returns: the data keys of its stop events' inputs. */
  returns: string[];
}

const BPMN_NS = 'http://www.omg.org/spec/BPMN/20100524/MODEL';
const RUNNER_NS = 'http://bpmn-runner/schema/1.0';

/**
 * The declared parameters and return values of a process XML, for a call_process or for_each to it: the data keys
 * the callee reads from its inputs and the caller copies back by output name (engine.go nested, calleeOutputs).
 * XML that does not parse has none.
 */
export function contractOf(xml: string): Contract {
  const doc = new DOMParser().parseFromString(xml, 'application/xml');
  const ios = (event: string, tag: string) =>
    [...doc.getElementsByTagNameNS(BPMN_NS, event)].flatMap((e) => [
      ...e.getElementsByTagNameNS(RUNNER_NS, tag),
    ]);
  const params = ios('startEvent', 'out').map((o) => o.getAttribute('key') ?? '');
  const returns = ios('endEvent', 'in')
    .filter((i) => i.getAttribute('source') === 'data')
    .map((i) => i.getAttribute('value') ?? '');
  return { params: unique(params).filter((k) => k !== '*'), returns: unique(returns) };
}
