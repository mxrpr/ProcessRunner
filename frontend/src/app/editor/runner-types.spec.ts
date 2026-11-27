import { runnerTypeOf } from './runner-types';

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
  });

  it('tells if and else gateways apart by runner:kind', () => {
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'if' }))?.type).toBe('if');
    expect(runnerTypeOf(bo('bpmn:ExclusiveGateway', { 'runner:kind': 'else' }))?.type).toBe('else');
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
