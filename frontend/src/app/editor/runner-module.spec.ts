// @ts-expect-error: bpmn-moddle declares no types for its main entry (see runner-io.spec.ts).
import { BpmnModdle } from 'bpmn-moddle';
import runnerModdle from '../../assets/runner-moddle.json';
import { createShape } from './runner-module';
import { RUNNER_TYPES, RunnerType, runnerTypeOf, timerDefinition } from './runner-types';

const def = (type: RunnerType) => RUNNER_TYPES.find((t) => t.type === type)!;

describe('createShape', () => {
  const moddle = new BpmnModdle({ runner: runnerModdle });
  // bpmn-js's BpmnFactory also assigns ids; the shape factory just wraps the business object.
  const bpmnFactory = { create: (type: string, attrs?: object) => moddle.create(type, attrs) };
  const elementFactory = { createShape: (attrs: object) => attrs };
  const create = (type: RunnerType) =>
    (createShape(elementFactory, bpmnFactory, def(type)) as { businessObject: any }).businessObject;

  it('creates a timer start with a timer definition, and a plain start without one', () => {
    const timer = create('timer_start');
    expect(timer.$type).toBe('bpmn:StartEvent');
    expect(timer.eventDefinitions.map((d: any) => d.$type)).toEqual(['bpmn:TimerEventDefinition']);
    expect(timerDefinition(timer)?.$parent).toBe(timer);
    expect(runnerTypeOf(timer)?.type).toBe('timer_start');
    const plain = create('start');
    expect(plain.eventDefinitions ?? []).toEqual([]);
    expect(runnerTypeOf(plain)?.type).toBe('start');
  });

  it('creates a webhook start with a message definition and an empty runner:io for its outputs', () => {
    const hook = create('webhook_start');
    expect(hook.$type).toBe('bpmn:StartEvent');
    expect(hook.eventDefinitions.map((d: any) => d.$type)).toEqual(['bpmn:MessageEventDefinition']);
    expect(hook.eventDefinitions[0].$parent).toBe(hook);
    expect(hook.extensionElements.values.map((v: any) => v.$type)).toEqual(['runner:Io']);
    expect(runnerTypeOf(hook)?.type).toBe('webhook_start');
    expect(timerDefinition(hook)).toBeUndefined();
  });

  it('round-trips the schedule in bpmn:timeCycle', async () => {
    const start = create('timer_start');
    start.id = 'start';
    const timer = timerDefinition(start)!;
    timer.id = 'td';
    timer.timeCycle = moddle.create('bpmn:FormalExpression', { body: '*/5 * * * *' });
    const process = moddle.create('bpmn:Process', { id: 'p', flowElements: [start] });
    const defs = moddle.create('bpmn:Definitions', {
      id: 'd',
      targetNamespace: 'x',
      rootElements: [process],
    });
    const { xml } = await moddle.toXML(defs);
    expect(xml).toContain(
      '<bpmn:timerEventDefinition id="td"><bpmn:timeCycle xsi:type="bpmn:tFormalExpression">*/5 * * * *</bpmn:timeCycle>',
    );
    const { rootElement, warnings } = await moddle.fromXML(xml);
    expect(warnings).toEqual([]);
    const loaded = rootElement.rootElements[0].flowElements[0];
    expect(runnerTypeOf(loaded)?.type).toBe('timer_start');
    expect(timerDefinition(loaded)?.timeCycle.body).toBe('*/5 * * * *');
  });

  it('gives a switch its kind and label', () => {
    const sw = create('switch');
    expect(sw.$type).toBe('bpmn:ExclusiveGateway');
    expect(sw.get('runner:kind')).toBe('switch');
    expect(sw.name).toBe('switch');
    expect(runnerTypeOf(sw)?.type).toBe('switch');
  });
});
