// Mapping between our 9 element types and BPMN elements (see README "Elements").
export type RunnerType =
  | 'start'
  | 'stop'
  | 'if'
  | 'else'
  | 'send_mail'
  | 'run_bash_ps'
  | 'call_process'
  | 'receive_mail'
  | 'ai_prompt';

export interface RunnerTypeDef {
  type: RunnerType;
  bpmnType: string;
  kind?: 'if' | 'else' | 'ai';
  icon: string;
  title: string;
  fields: string[];
}

export const RUNNER_TYPES: RunnerTypeDef[] = [
  {
    type: 'start',
    bpmnType: 'bpmn:StartEvent',
    icon: 'bpmn-icon-start-event-none',
    title: 'Start',
    fields: [],
  },
  {
    type: 'stop',
    bpmnType: 'bpmn:EndEvent',
    icon: 'bpmn-icon-end-event-none',
    title: 'Stop',
    fields: [],
  },
  {
    type: 'if',
    bpmnType: 'bpmn:ExclusiveGateway',
    kind: 'if',
    icon: 'bpmn-icon-gateway-xor',
    title: 'If',
    fields: ['condition'],
  },
  {
    type: 'else',
    bpmnType: 'bpmn:ExclusiveGateway',
    kind: 'else',
    icon: 'bpmn-icon-gateway-none',
    title: 'Else (optional condition = else-if)',
    fields: ['condition'],
  },
  {
    type: 'send_mail',
    bpmnType: 'bpmn:SendTask',
    icon: 'bpmn-icon-send-task',
    title: 'Send mail',
    fields: ['to', 'subject', 'body'],
  },
  {
    type: 'run_bash_ps',
    bpmnType: 'bpmn:ScriptTask',
    icon: 'bpmn-icon-script-task',
    title: 'Run bash / pwsh',
    fields: ['shell', 'script', 'outputVar', 'timeoutSec'],
  },
  {
    type: 'call_process',
    bpmnType: 'bpmn:CallActivity',
    icon: 'bpmn-icon-call-activity',
    title: 'Call process',
    fields: ['process', 'inputs', 'outputs'],
  },
  {
    type: 'receive_mail',
    bpmnType: 'bpmn:ReceiveTask',
    icon: 'bpmn-icon-receive-task',
    title: 'Receive mail',
    fields: ['from', 'subject', 'outputVar', 'timeoutSec', 'pollSec'],
  },
  {
    type: 'ai_prompt',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'ai',
    icon: 'bpmn-icon-service-task',
    title: 'AI prompt',
    fields: ['system', 'prompt', 'outputVar', 'timeoutSec'],
  },
];

/** BPMN types whose runner:kind picks our type. */
const KINDED = new Set(RUNNER_TYPES.filter((t) => t.kind).map((t) => t.bpmnType));

/** Minimal moddle surface we read: `$type` and namespaced attribute access. */
interface BusinessObject {
  $type: string;
  get(name: string): unknown;
}

/** Our type for a BPMN business object, or undefined when it is not one of ours (e.g. a sequence flow, or a gateway or service task without runner:kind). */
export function runnerTypeOf(bo: BusinessObject | undefined): RunnerTypeDef | undefined {
  if (!bo) return undefined;
  const kind = KINDED.has(bo.$type) ? bo.get('runner:kind') : undefined;
  return RUNNER_TYPES.find((t) => t.bpmnType === bo.$type && t.kind === kind);
}

/** Diagram a new process starts from: one start event. */
export const NEW_DIAGRAM = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:bpmndi="http://www.omg.org/spec/BPMN/20100524/DI" xmlns:dc="http://www.omg.org/spec/DD/20100524/DC" xmlns:runner="http://bpmn-runner/schema/1.0" id="Definitions_1" targetNamespace="http://bpmn.io/schema/bpmn">
  <bpmn:process id="Process_1" isExecutable="true">
    <bpmn:startEvent id="StartEvent_1" />
  </bpmn:process>
  <bpmndi:BPMNDiagram id="BPMNDiagram_1">
    <bpmndi:BPMNPlane id="BPMNPlane_1" bpmnElement="Process_1">
      <bpmndi:BPMNShape id="StartEvent_1_di" bpmnElement="StartEvent_1">
        <dc:Bounds x="152" y="102" width="36" height="36" />
      </bpmndi:BPMNShape>
    </bpmndi:BPMNPlane>
  </bpmndi:BPMNDiagram>
</bpmn:definitions>
`;
