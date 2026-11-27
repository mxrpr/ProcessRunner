// Mapping between our 13 element types and BPMN elements (see README "Elements").
export type RunnerType =
  | 'start'
  | 'stop'
  | 'if'
  | 'else'
  | 'send_mail'
  | 'run_bash_ps'
  | 'call_process'
  | 'receive_mail'
  | 'ai_prompt'
  | 'http_request'
  | 'set_data'
  | 'transform'
  | 'wait';

/** One input parameter of an element type. */
export interface InputDef {
  name: string;
  label: string;
  /** Text only and passed on as written, no data key source: the script and the condition. */
  raw?: boolean;
  /** Rows of a textarea; unset is a one-line input. */
  rows?: number;
}

export interface RunnerTypeDef {
  type: RunnerType;
  bpmnType: string;
  kind?: 'if' | 'else' | 'ai' | 'http' | 'set' | 'transform' | 'wait';
  icon: string;
  title: string;
  /** Settings that are not data, edited as runner:* attributes. */
  fields: string[];
  // Parameters, mapped in runner:io (README "Parameters"; the backend has the same list in io.go).
  inputs: InputDef[];
  outputs: string[];
  /** User-named inputs: env vars of a script, callee data keys of a call. */
  extraInputs?: boolean;
  /** User-named outputs: callee data keys of a call. */
  extraOutputs?: boolean;
  /** kv:<name> and kv:* outputs from the key=value lines of the output text. */
  kv?: boolean;
  /** User-named outputs <prefix><name> picked from the result: http_request's json: and header:. */
  outputPrefixes?: string[];
  /** Each input is written to the data key of its name, in order, with the extra source calc; no outputs. */
  assign?: boolean;
}

const CONDITION: InputDef = {
  name: 'condition',
  label: 'Condition (e.g. ${count} > 3)',
  raw: true,
};

export const RUNNER_TYPES: RunnerTypeDef[] = [
  {
    type: 'start',
    bpmnType: 'bpmn:StartEvent',
    icon: 'bpmn-icon-start-event-none',
    title: 'Start',
    fields: [],
    inputs: [],
    outputs: [],
  },
  {
    type: 'stop',
    bpmnType: 'bpmn:EndEvent',
    icon: 'bpmn-icon-end-event-none',
    title: 'Stop',
    fields: [],
    inputs: [],
    outputs: [],
  },
  {
    type: 'if',
    bpmnType: 'bpmn:ExclusiveGateway',
    kind: 'if',
    icon: 'bpmn-icon-gateway-xor',
    title: 'If',
    fields: [],
    inputs: [CONDITION],
    outputs: [],
  },
  {
    type: 'else',
    bpmnType: 'bpmn:ExclusiveGateway',
    kind: 'else',
    icon: 'bpmn-icon-gateway-none',
    title: 'Else (optional condition = else-if)',
    fields: [],
    inputs: [{ ...CONDITION, label: 'Condition (optional: else-if)' }],
    outputs: [],
  },
  {
    type: 'send_mail',
    bpmnType: 'bpmn:SendTask',
    icon: 'bpmn-icon-send-task',
    title: 'Send mail',
    fields: [],
    inputs: [
      { name: 'to', label: 'To' },
      { name: 'subject', label: 'Subject' },
      { name: 'body', label: 'Body', rows: 5 },
    ],
    outputs: ['status'],
  },
  {
    type: 'run_bash_ps',
    bpmnType: 'bpmn:ScriptTask',
    icon: 'bpmn-icon-script-task',
    title: 'Run bash / pwsh',
    fields: ['shell', 'timeoutSec'],
    inputs: [{ name: 'script', label: 'Script', raw: true, rows: 8 }],
    outputs: ['stdout', 'stderr', 'exitCode'],
    extraInputs: true,
    kv: true,
  },
  {
    type: 'call_process',
    bpmnType: 'bpmn:CallActivity',
    icon: 'bpmn-icon-call-activity',
    title: 'Call process',
    fields: ['process'],
    inputs: [],
    outputs: [],
    extraInputs: true,
    extraOutputs: true,
  },
  {
    type: 'receive_mail',
    bpmnType: 'bpmn:ReceiveTask',
    icon: 'bpmn-icon-receive-task',
    title: 'Receive mail',
    fields: ['timeoutSec', 'pollSec'],
    inputs: [
      { name: 'from', label: 'From contains (optional)' },
      { name: 'subject', label: 'Subject contains (optional)' },
    ],
    outputs: ['from', 'subject', 'body', 'date'],
  },
  {
    type: 'ai_prompt',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'ai',
    icon: 'bpmn-icon-service-task',
    title: 'AI prompt',
    fields: ['timeoutSec'],
    inputs: [
      { name: 'system', label: 'System prompt (optional)', rows: 3 },
      { name: 'prompt', label: 'Prompt', rows: 8 },
    ],
    outputs: ['reply'],
    kv: true,
  },
  {
    type: 'http_request',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'http',
    icon: 'bpmn-icon-service',
    title: 'HTTP request',
    fields: ['timeoutSec', 'authSecret', 'authHeader', 'authPrefix'],
    inputs: [
      { name: 'url', label: 'URL' },
      { name: 'method', label: 'Method (default GET)' },
      { name: 'headers', label: 'Headers (one Name: value per line)', rows: 3 },
      { name: 'body', label: 'Body', rows: 5 },
    ],
    outputs: ['status', 'body'],
    outputPrefixes: ['json:', 'header:'],
  },
  {
    type: 'set_data',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'set',
    icon: 'bpmn-icon-data-object',
    title: 'Set data (values and calculations)',
    fields: [],
    inputs: [],
    outputs: [],
    extraInputs: true,
    assign: true,
  },
  {
    type: 'transform',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'transform',
    icon: 'bpmn-icon-screw-wrench',
    title: 'Transform text (JSON, regex, split...)',
    fields: ['op', 'arg', 'arg2'],
    inputs: [{ name: 'value', label: 'Value' }],
    outputs: ['result'],
  },
  {
    type: 'wait',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'wait',
    icon: 'bpmn-icon-intermediate-event-catch-timer',
    title: 'Wait (seconds or until a time)',
    fields: [],
    inputs: [
      { name: 'seconds', label: 'Seconds (max 3600; set this or Until)' },
      { name: 'until', label: 'Until HH:MM (server time, next occurrence, max 1 h away)' },
    ],
    outputs: ['waitedSec'],
  },
];

/** Whether elements of this type have parameters, mapped in runner:io. */
export function hasParams(def: RunnerTypeDef): boolean {
  return def.inputs.length + def.outputs.length > 0 || !!def.extraInputs;
}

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
