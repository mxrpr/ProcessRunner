import ioSpecs from './io-specs.json';
import { RUNNER_TYPES, RunnerTypeDef, runnerTypeOf } from './runner-types';

const bo = ($type: string, attrs: Record<string, string> = {}) => ({
  $type,
  get: (n: string) => attrs[n],
});

describe('runnerTypeOf', () => {
  it('maps each BPMN element to our type', () => {
    expect(runnerTypeOf(bo('bpmn:StartEvent'))?.type).toBe('start');
    expect(runnerTypeOf(bo('bpmn:EndEvent'))?.type).toBe('stop');
    expect(runnerTypeOf(bo('bpmn:SendTask'))?.type).toBe('send_mail');
    expect(runnerTypeOf(bo('bpmn:ScriptTask'))?.type).toBe('run_bash_ps');
    expect(runnerTypeOf(bo('bpmn:CallActivity'))?.type).toBe('call_process');
    expect(runnerTypeOf(bo('bpmn:ReceiveTask'))?.type).toBe('receive_mail');
    expect(runnerTypeOf(bo('bpmn:ServiceTask', { 'runner:kind': 'ai' }))?.type).toBe('ai_prompt');
    const service = (kind: string) => runnerTypeOf(bo('bpmn:ServiceTask', { 'runner:kind': kind }));
    expect(service('http')?.type).toBe('http_request');
    expect(service('set')?.type).toBe('set_data');
    expect(service('transform')?.type).toBe('transform');
    expect(service('wait')?.type).toBe('wait');
    expect(service('foreach')?.type).toBe('for_each');
  });

  it('tells a timer start and a webhook start from a plain start by their event definition', () => {
    const start = (defs: { $type: string }[]) => ({
      $type: 'bpmn:StartEvent',
      get: (n: string) => (n === 'eventDefinitions' ? defs : undefined),
    });
    expect(runnerTypeOf(start([{ $type: 'bpmn:TimerEventDefinition' }]))?.type).toBe('timer_start');
    expect(runnerTypeOf(start([]))?.type).toBe('start');
    expect(runnerTypeOf(start([{ $type: 'bpmn:MessageEventDefinition' }]))?.type).toBe(
      'webhook_start',
    );
    // Another event definition is not ours.
    expect(runnerTypeOf(start([{ $type: 'bpmn:SignalEventDefinition' }]))?.type).toBe('start');
    // Only a start event: the definition of another event does not make it ours.
    const end = { ...start([{ $type: 'bpmn:MessageEventDefinition' }]), $type: 'bpmn:EndEvent' };
    expect(runnerTypeOf(end)?.type).toBe('stop');
  });

  it('tells if and else gateways apart by runner:kind', () => {
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'if' }))?.type).toBe('if');
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'else' }))?.type).toBe('else');
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'switch' }))?.type).toBe(
      'switch',
    );
  });

  it('returns undefined for elements that are not ours', () => {
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway'))).toBeUndefined();
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'loop' }))).toBeUndefined();
    expect(runnerTypeOf(bo('bpmn:ServiceTask'))).toBeUndefined();
    expect(runnerTypeOf(bo('bpmn:ServiceTask', { 'runner:kind': 'if' }))).toBeUndefined();
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'ai' }))).toBeUndefined();
    expect(runnerTypeOf(bo('bpmn:ReceiveTask', { 'runner:kind': 'ai' }))?.type).toBe(
      'receive_mail',
    );
    expect(runnerTypeOf(bo('bpmn:SequenceFlow'))).toBeUndefined();
    expect(runnerTypeOf(bo('bpmn:Task', { 'runner:kind': 'if' }))).toBeUndefined();
    expect(runnerTypeOf(undefined)).toBeUndefined();
  });
});

describe('RUNNER_TYPES', () => {
  // io-specs.json is the backend's ioSpecs (go test -run TestIoSpecsGolden -update writes it).
  it('has the parameters and flags of the backend ioSpecs, for the same types', () => {
    const mapped = (t: RunnerTypeDef) =>
      t.inputs.length > 0 ||
      t.outputs.length > 0 ||
      !!(t.extraInputs || t.extraOutputs || t.kv || t.outputPrefixes || t.assign);
    const spec = (t: RunnerTypeDef) => ({
      inputs: t.inputs.map((i) => i.name),
      outputs: t.outputs,
      raw: t.inputs.find((i) => i.raw)?.name,
      extraInputs: t.extraInputs,
      extraOutputs: t.extraOutputs,
      kv: t.kv,
      outputPrefixes: t.outputPrefixes,
      assign: t.assign,
    });
    // A timer start is a start in the backend (its timer definition is not a type of its own).
    const byType = (type: string) => RUNNER_TYPES.find((t) => t.type === type)!;
    expect(spec(byType('timer_start'))).toEqual(spec(byType('start')));
    const params = Object.fromEntries(
      RUNNER_TYPES.filter((t) => mapped(t) && t.type !== 'timer_start').map((t) => [
        t.type,
        spec(t),
      ]),
    );
    expect(params).toEqual(ioSpecs);
  });
});
