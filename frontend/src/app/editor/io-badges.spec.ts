// @ts-expect-error: bpmn-moddle declares no types for its main entry (see runner-io.spec.ts).
import { BpmnModdle } from 'bpmn-moddle';
import runnerModdle from '../../assets/runner-moddle.json';
import { DataFlowView } from './io-badges';

const XML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:runner="http://bpmn-runner/schema/1.0" id="d" targetNamespace="x">
  <bpmn:process id="p">
    <bpmn:startEvent id="start" name="Begin"><bpmn:extensionElements><runner:io>
      <runner:out name="customer" key="customer"/>
    </runner:io></bpmn:extensionElements></bpmn:startEvent>
    <bpmn:serviceTask id="http" runner:kind="http"><bpmn:extensionElements><runner:io>
      <runner:in name="body" source="text" value="\${customer} \${&lt;b&gt;x}"/>
    </runner:io></bpmn:extensionElements></bpmn:serviceTask>
  </bpmn:process>
</bpmn:definitions>`;

describe('DataFlowView', () => {
  it('adds escaped badges under elements and their labels, and toggles the data-flow lines', async () => {
    const { rootElement } = await new BpmnModdle({ runner: runnerModdle }).fromXML(XML);
    const process = rootElement.rootElements[0];
    const [startBo, httpBo] = process.flowElements;
    const start = {
      id: 'start',
      businessObject: startBo,
      ...{ x: 0, y: 0, width: 36, height: 36 },
      label: { x: -10, y: 40, width: 56, height: 14 },
    };
    const http = { id: 'http', businessObject: httpBo, x: 200, y: 0, width: 100, height: 80 };
    const elements = [{ id: 'p', businessObject: process }, start, { labelTarget: start }, http];

    const handlers: Record<string, () => void> = {};
    const eventBus = { on: (name: string, fn: () => void) => (handlers[name] = fn) };
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    const layer = document.createElementNS('http://www.w3.org/2000/svg', 'g');
    const canvas = { _svg: svg, getLayer: () => layer };
    const added: { id: string; position: object; html: HTMLElement }[] = [];
    const overlays = {
      remove: () => added.splice(0),
      add: (el: { id: string }, type: string, o: { position: object; html: HTMLElement }) =>
        type === 'runner-io' && added.push({ id: el.id, ...o }),
    };
    const registry = { filter: (fn: (e: object) => boolean) => elements.filter(fn) };
    const view = new DataFlowView(eventBus, canvas, overlays, registry);
    handlers['diagram.init']();
    handlers['commandStack.changed']();

    expect(added.map((a) => [a.id, a.position, a.html.textContent])).toEqual([
      ['start', { top: 56, left: -10 }, 'out: customer'],
      ['http', { bottom: -4, left: 0 }, 'in: body ← ${customer} ${<b>x}'],
    ]);
    expect(added[1].html.querySelector('b')).toBeNull();
    const line = layer.querySelector('path');
    expect(line?.getAttribute('d')).toBe('M36 20Q121 -5 200 35');
    expect(layer.querySelector('text')?.textContent).toBe('customer');
    expect(svg.querySelector('marker')?.id).toBe(line?.getAttribute('marker-end')?.slice(5, -1));

    view.showLines(false);
    view.refresh();
    expect(layer.getAttribute('display')).toBe('none');
    expect(added).toHaveLength(2);
    view.showLines(true);
    expect(layer.getAttribute('display')).toBe('inline');
  });
});
