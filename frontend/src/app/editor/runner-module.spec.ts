// @ts-expect-error: bpmn-moddle declares no types for its main entry (see runner-io.spec.ts).
import { BpmnModdle } from 'bpmn-moddle';
import runnerModdle from '../../assets/runner-moddle.json';
import { createShape, RunnerConfig, runnerModule } from './runner-module';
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

describe('Map data at the element', () => {
  const moddle = new BpmnModdle({ runner: runnerModdle });
  const bpmnFactory = { create: (type: string, attrs?: object) => moddle.create(type, attrs) };
  const elementFactory = { createShape: (attrs: object) => attrs };
  const shape = (type: RunnerType) => createShape(elementFactory, bpmnFactory, def(type));
  const plain = (type: string) => ({ type, businessObject: moddle.create(type) });

  const setup = (config: RunnerConfig) => {
    const Provider = runnerModule.runnerContextPadProvider[1] as any;
    let dblclick: (e: { element: any }) => unknown = () => undefined;
    const eventBus = {
      on: (name: string, priority: number, fn: typeof dblclick) => {
        // Above the 1000 of bpmn-js's label editing, so it is not also started.
        if (name === 'element.dblclick' && priority > 1000) dblclick = fn;
      },
    };
    const provider = new Provider({ registerProvider() {} }, {}, {}, {}, {}, eventBus, config);
    const entries = (element: any) =>
      provider.getContextPadEntries(element)({ connect: {}, delete: {} }) as Record<string, any>;
    return { entries, dblclick: (element: any) => dblclick({ element }) };
  };

  it('offers Map data on every runner element type, and its click opens that element', () => {
    const opened: any[] = [];
    const { entries } = setup({ allowScript: true, mapData: (e) => opened.push(e) });
    const types = RUNNER_TYPES.map((t) => t.type);
    expect(types).toHaveLength(17);
    for (const type of types) {
      const el = shape(type);
      const entry = entries(el)['runner-map-data'];
      expect(entry?.title, type).toBe('Map data');
      entry.action.click();
      expect(opened.at(-1), type).toBe(el);
    }
    expect(opened).toHaveLength(17);
  });

  it('offers no Map data on a comment, a flow or a label', () => {
    const { entries } = setup({ allowScript: true, mapData: () => undefined });
    const label = { type: 'label', businessObject: shape('send_mail').businessObject };
    for (const el of [plain('bpmn:TextAnnotation'), plain('bpmn:SequenceFlow'), label]) {
      expect(Object.keys(entries(el)), el.type).toEqual(['connect', 'delete']);
    }
    expect(Object.keys(entries(shape('stop')))).toEqual(['connect', 'delete', 'runner-map-data']);
  });

  it('opens the mapping on a double-click on a runner shape and stops label editing there', () => {
    const opened: any[] = [];
    const { dblclick } = setup({ allowScript: false, mapData: (e) => opened.push(e) });
    const task = shape('send_mail');
    const start = shape('start');
    expect(dblclick(task)).toBe(false);
    expect(dblclick(start)).toBe(false);
    expect(opened).toEqual([task, start]);
    // Comments and names on external labels are still edited by bpmn-js.
    expect(dblclick(plain('bpmn:TextAnnotation'))).toBeUndefined();
    expect(dblclick({ type: 'label', businessObject: start.businessObject })).toBeUndefined();
    expect(opened).toHaveLength(2);
  });
});
