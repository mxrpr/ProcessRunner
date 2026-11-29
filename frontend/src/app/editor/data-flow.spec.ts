// @ts-expect-error: bpmn-moddle declares no types for its main entry (see runner-io.spec.ts).
import { BpmnModdle } from 'bpmn-moddle';
import runnerModdle from '../../assets/runner-moddle.json';
import { badgeLines, contractOf, dataEdges, dataUse, flowPath, refs, shortList } from './data-flow';
import { ModdleElement } from './runner-io';

const io = (...rows: string[]) =>
  `<bpmn:extensionElements><runner:io>${rows.join('')}</runner:io></bpmn:extensionElements>`;
const inp = (name: string, source: string, value: string) =>
  `<runner:in name="${name}" source="${source}" value="${value}"/>`;
const out = (name: string, key: string) => `<runner:out name="${name}" key="${key}"/>`;

const XML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:runner="http://bpmn-runner/schema/1.0" id="d" targetNamespace="x">
  <bpmn:process id="p">
    <bpmn:startEvent id="start">${io(out('customer', 'customer'))}</bpmn:startEvent>
    <bpmn:serviceTask id="http" runner:kind="http">${io(
      inp('url', 'data', 'api_url'),
      inp('body', 'text', 'Hi \${customer} and \${customer}'),
      out('status', 'http_status'),
      out('json:x', ''),
    )}</bpmn:serviceTask>
    <bpmn:serviceTask id="set" runner:kind="set">${io(
      inp('total', 'calc', '\${http_status} * 2'),
      inp('vat', 'text', '7'),
    )}</bpmn:serviceTask>
    <bpmn:scriptTask id="script">${io(
      inp('script', 'text', 'echo \${ignored}'),
      inp('X', 'data', 'total'),
      out('kv:*', '*'),
    )}</bpmn:scriptTask>
    <bpmn:exclusiveGateway id="if" runner:kind="if">${io(inp('condition', 'text', '\${total} &gt; 3'))}</bpmn:exclusiveGateway>
    <bpmn:exclusiveGateway id="sw" runner:kind="switch" default="f3"/>
    <bpmn:sequenceFlow id="f1" sourceRef="sw" targetRef="stop" runner:condition="\${vat} = 7"/>
    <bpmn:sequenceFlow id="f2" sourceRef="sw" targetRef="stop" runner:condition="\${customer} = \${total}"/>
    <bpmn:sequenceFlow id="f3" sourceRef="sw" targetRef="stop"/>
    <bpmn:endEvent id="stop">${io(inp('result', 'data', 'total'), inp('note', 'text', 'done'))}</bpmn:endEvent>
  </bpmn:process>
</bpmn:definitions>`;

describe('data flow', () => {
  let el: Record<string, ModdleElement>;
  beforeAll(async () => {
    const moddle = new BpmnModdle({ runner: runnerModdle });
    const { rootElement, warnings } = await moddle.fromXML(XML);
    expect(warnings).toEqual([]);
    const nodes = rootElement.rootElements[0].flowElements as ModdleElement[];
    el = Object.fromEntries(nodes.map((n) => [n.get('id'), n]));
  });

  it('finds ${key} refs once each, in order, like the backend varRe', () => {
    expect(refs('${a} + ${b} - ${a} ${} $a {c}')).toEqual(['a', 'b']);
  });

  it('reads data keys, ${key} in texts, calcs and conditions, and writes outputs, rows and parameters', () => {
    expect(dataUse(el['start'])).toEqual({ reads: [], writes: ['customer'] });
    expect(dataUse(el['http'])).toEqual({
      reads: ['api_url', 'customer'],
      writes: ['http_status'],
    });
    expect(dataUse(el['set'])).toEqual({ reads: ['http_status'], writes: ['total', 'vat'] });
    // The script text is passed on as written; kv:* writes keys known only at run time.
    expect(dataUse(el['script'])).toEqual({ reads: ['total'], writes: [] });
    expect(dataUse(el['if'])).toEqual({ reads: ['total'], writes: [] });
    expect(dataUse(el['sw'])).toEqual({ reads: ['vat', 'customer', 'total'], writes: [] });
    expect(dataUse(el['stop'])).toEqual({ reads: ['total'], writes: [] });
    expect(dataUse(el['f1'])).toEqual({ reads: [], writes: [] });
  });

  it('builds the badge lines of each element', () => {
    expect(badgeLines(el['start'])).toEqual(['out: customer']);
    expect(badgeLines(el['http'])).toEqual([
      'in: url ← api_url, body ← ${customer}',
      'out: status → http_status',
    ]);
    expect(badgeLines(el['set'])).toEqual(['in: http_status', 'out: total, vat']);
    expect(badgeLines(el['script'])).toEqual(['in: script, X ← total', 'out: all key=value lines']);
    expect(badgeLines(el['if'])).toEqual(['in: total']);
    expect(badgeLines(el['sw'])).toEqual(['in: vat, customer, total']);
    expect(badgeLines(el['stop'])).toEqual(['in: result ← total, note']);
    expect(badgeLines(el['f1'])).toEqual([]);
  });

  it('shortens a long list', () => {
    expect(shortList(['a', 'b', 'c', 'd'])).toBe('a, b, c, d');
    expect(shortList(['a', 'b', 'c', 'd', 'e', 'f'])).toBe('a, b, c, d +2');
  });

  it('draws one edge per writer and reader pair, never to itself, with all keys', () => {
    const ids = ['start', 'http', 'set', 'script', 'if', 'sw', 'stop'];
    const uses = ids.map((id) => ({ id, use: dataUse(el[id]) }));
    expect(dataEdges(uses)).toEqual([
      { from: 'start', to: 'http', keys: ['customer'] },
      { from: 'start', to: 'sw', keys: ['customer'] },
      { from: 'http', to: 'set', keys: ['http_status'] },
      { from: 'set', to: 'script', keys: ['total'] },
      { from: 'set', to: 'if', keys: ['total'] },
      { from: 'set', to: 'sw', keys: ['total', 'vat'] },
      { from: 'set', to: 'stop', keys: ['total'] },
    ]);
    expect(dataEdges([{ id: 'a', use: { reads: ['k'], writes: ['k'] } }])).toEqual([]);
  });

  it('curves a line between the borders, the way back on the other side', () => {
    const a = { x: 0, y: 0, width: 100, height: 80 };
    const b = { x: 300, y: 0, width: 100, height: 80 };
    expect(flowPath(a, b)).toEqual({ d: 'M100 40Q200 0 300 40', x: 200, y: 20 });
    expect(flowPath(b, a)).toEqual({ d: 'M300 40Q200 80 100 40', x: 200, y: 60 });
  });

  it('reads the parameters and data return values of a process XML', () => {
    const callee = `<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:runner="http://bpmn-runner/schema/1.0">
      <bpmn:process id="p">
        <bpmn:startEvent id="s">${io(out('customer', 'customer'), out('id', 'id'), out('body', ''))}</bpmn:startEvent>
        <bpmn:serviceTask id="t" runner:kind="set">${io(inp('ignored', 'text', '1'))}</bpmn:serviceTask>
        <bpmn:endEvent id="e1">${io(inp('total', 'data', 'total'), inp('note', 'text', 'x'))}</bpmn:endEvent>
        <bpmn:endEvent id="e2">${io(inp('res', 'data', 'y'), inp('total', 'data', 'total'))}</bpmn:endEvent>
      </bpmn:process>
    </bpmn:definitions>`;
    expect(contractOf(callee)).toEqual({ params: ['customer', 'id'], returns: ['total', 'y'] });
    expect(contractOf('not xml')).toEqual({ params: [], returns: [] });
  });
});
