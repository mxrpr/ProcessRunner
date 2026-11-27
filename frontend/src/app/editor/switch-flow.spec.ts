// @ts-expect-error: bpmn-moddle declares no types for its main entry (see runner-io.spec.ts).
import { BpmnModdle } from 'bpmn-moddle';
import runnerModdle from '../../assets/runner-moddle.json';
import { ModdleElement } from './runner-io';
import { branches, conditionProps, switchOf } from './switch-flow';

// A switch sw with flows in document order f1, f2, f3, f4 (f3 the default; only two of them listed as
// <bpmn:outgoing>) and an if gateway.
const XML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:runner="http://bpmn-runner/schema/1.0" id="d" targetNamespace="x">
  <bpmn:process id="p">
    <bpmn:exclusiveGateway id="sw" runner:kind="switch" default="f3">
      <bpmn:outgoing>f4</bpmn:outgoing><bpmn:outgoing>f3</bpmn:outgoing>
    </bpmn:exclusiveGateway>
    <bpmn:exclusiveGateway id="if1" runner:kind="if" />
    <bpmn:endEvent id="e" />
    <bpmn:sequenceFlow id="f1" name="high" sourceRef="sw" targetRef="e" runner:condition="\${p} == high" runner:order="2" />
    <bpmn:sequenceFlow id="f2" sourceRef="sw" targetRef="e" runner:condition="\${p} == low" />
    <bpmn:sequenceFlow id="f3" name="other" sourceRef="sw" targetRef="e" />
    <bpmn:sequenceFlow id="f4" sourceRef="sw" targetRef="e" runner:condition="\${p} == mid" runner:order="-1" />
    <bpmn:sequenceFlow id="f5" sourceRef="if1" targetRef="e" />
  </bpmn:process>
</bpmn:definitions>`;

async function load() {
  const moddle = new BpmnModdle({ runner: runnerModdle });
  const { rootElement } = await moddle.fromXML(XML);
  const els = (rootElement as ModdleElement)
    .get('rootElements')[0]
    .get('flowElements') as ModdleElement[];
  return Object.fromEntries(els.map((e) => [e.get('id'), e]));
}

describe('switch branches', () => {
  it('finds the switch a flow leaves', async () => {
    const el = await load();
    expect(switchOf(el['f1'])).toBe(el['sw']);
    expect(switchOf(el['f5'])).toBeUndefined(); // leaves an if gateway
    expect(switchOf(el['sw'])).toBeUndefined(); // not a flow
  });

  it('lists branches by order, ties in document order, the default last', async () => {
    const el = await load();
    const list = branches(el['sw']);
    // f4 (-1), f2 (unset = 0), f1 (2), then the default f3; by sourceRef, so the incomplete
    // <bpmn:outgoing> list (as in XML written by hand or by seed.py) does not matter.
    expect(list.map((b) => b.id)).toEqual(['f4', 'f2', 'f1', 'f3']);
    expect(list[2]).toEqual(
      expect.objectContaining({
        name: 'high',
        condition: '${p} == high',
        order: '2',
        isDefault: false,
      }),
    );
    expect(list[3]).toEqual(
      expect.objectContaining({ name: 'other', condition: '', isDefault: true }),
    );
  });

  it('keeps document order for equal orders', async () => {
    const el = await load();
    el['f4'].set('runner:order', '0');
    el['f1'].set('runner:order', undefined);
    expect(branches(el['sw']).map((b) => b.id)).toEqual(['f1', 'f2', 'f4', 'f3']);
  });

  it('shows the condition as the label only while the flow has no name of its own', async () => {
    const el = await load();
    const [f4, f2, f1] = branches(el['sw']);
    expect(conditionProps(f2, '${p} == x')).toEqual({
      'runner:condition': '${p} == x',
      name: '${p} == x',
    });
    expect(conditionProps(f1, '${p} == x')).toEqual({ 'runner:condition': '${p} == x' });
    // The name was the old condition (set by the panel): it follows the new one.
    f4.name = f4.condition;
    expect(conditionProps(f4, '${p} == y')).toEqual({
      'runner:condition': '${p} == y',
      name: '${p} == y',
    });
    // Clearing it (the flow became the default) removes the condition and its label.
    expect(conditionProps(f4, '')).toEqual({ 'runner:condition': undefined, name: undefined });
  });
});
