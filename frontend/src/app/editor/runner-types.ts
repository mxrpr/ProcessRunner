// Mapping between our element types and BPMN elements (see README "Elements").
export type RunnerType =
  | 'start'
  /** A start event with a timer definition; the backend's type is start. */
  | 'timer_start'
  /** A start event with a message definition: an HTTP POST to the process's webhook URL starts it. */
  | 'webhook_start'
  | 'stop'
  | 'if'
  | 'else'
  | 'switch'
  | 'send_mail'
  | 'run_bash_ps'
  | 'call_process'
  | 'for_each'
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
  kind?: 'if' | 'else' | 'switch' | 'ai' | 'http' | 'set' | 'transform' | 'wait' | 'foreach';
  /** The event definition that makes a start event this type: a timer, or a message (webhook start). */
  eventDefinition?: 'bpmn:TimerEventDefinition' | 'bpmn:MessageEventDefinition';
  icon: string;
  title: string;
  /** Settings that are not data, edited as runner:* attributes. */
  fields: string[];
  // Parameters, mapped in runner:io (README "Parameters"; the backend has the same list in io.go).
  inputs: InputDef[];
  outputs: string[];
  /** What each fixed output holds, shown next to its name (frontend only). */
  outputHints?: Record<string, string>;
  /** User-named inputs: env vars of a script, callee data keys of a call or for_each, the declared return values
   * of a stop (source data; documentation only, the engine ignores them). */
  extraInputs?: boolean;
  /** User-named outputs: callee data keys of a call or for_each, the declared parameters of a start or timer
   * start (key = name; documentation only, a run writes none). */
  extraOutputs?: boolean;
  /** kv:<name> and kv:* outputs from the key=value lines of the output text. */
  kv?: boolean;
  /** User-named outputs <prefix><name> picked from the result: json: and header: of http_request and
   * webhook_start, the latter's query:, for_each's collect:. */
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
    extraOutputs: true,
  },
  {
    type: 'timer_start',
    bpmnType: 'bpmn:StartEvent',
    eventDefinition: 'bpmn:TimerEventDefinition',
    icon: 'bpmn-icon-start-event-timer',
    title: 'Timer start',
    fields: ['timeCycle'],
    inputs: [],
    outputs: [],
    extraOutputs: true,
  },
  {
    type: 'webhook_start',
    bpmnType: 'bpmn:StartEvent',
    eventDefinition: 'bpmn:MessageEventDefinition',
    icon: 'bpmn-icon-start-event-message',
    title: 'Webhook start (HTTP POST)',
    fields: [],
    inputs: [],
    outputs: ['body', 'method'],
    outputHints: { body: 'request body text', method: 'HTTP method of the request' },
    outputPrefixes: ['json:', 'header:', 'query:'],
  },
  {
    type: 'stop',
    bpmnType: 'bpmn:EndEvent',
    icon: 'bpmn-icon-end-event-none',
    title: 'Stop',
    fields: [],
    inputs: [],
    outputs: [],
    extraInputs: true,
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
    type: 'switch',
    bpmnType: 'bpmn:ExclusiveGateway',
    kind: 'switch',
    icon: 'runner-icon-switch',
    title: 'Switch (first true branch, else the default)',
    fields: [],
    inputs: [],
    outputs: [],
  },
  {
    type: 'send_mail',
    bpmnType: 'bpmn:SendTask',
    icon: 'bpmn-icon-send-task',
    title: 'Send mail',
    fields: [],
    inputs: [
      { name: 'to', label: 'Recipient address (To)' },
      { name: 'subject', label: 'Mail subject' },
      { name: 'body', label: 'Mail text (body)', rows: 5 },
    ],
    outputs: ['status'],
    outputHints: { status: '"sent" once sent' },
  },
  {
    type: 'run_bash_ps',
    bpmnType: 'bpmn:ScriptTask',
    icon: 'bpmn-icon-script-task',
    title: 'Run bash / pwsh',
    fields: ['shell', 'timeoutSec'],
    inputs: [{ name: 'script', label: 'Script text', raw: true, rows: 8 }],
    outputs: ['stdout', 'stderr', 'exitCode'],
    outputHints: {
      stdout: 'script output text',
      stderr: 'script error text',
      exitCode: 'exit code, 0 = success',
    },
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
    type: 'for_each',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'foreach',
    icon: 'bpmn-icon-sequential-mi-marker',
    title: 'For each (call a process per item)',
    fields: ['process', 'separator', 'itemKey', 'indexKey', 'maxItems'],
    inputs: [{ name: 'items', label: 'Items to loop over (JSON array, lines or commas)', rows: 3 }],
    outputs: ['count'],
    outputHints: { count: 'number of items' },
    extraInputs: true,
    extraOutputs: true,
    outputPrefixes: ['collect:'],
  },
  {
    type: 'receive_mail',
    bpmnType: 'bpmn:ReceiveTask',
    icon: 'bpmn-icon-receive-task',
    title: 'Receive mail',
    fields: ['timeoutSec', 'pollSec'],
    inputs: [
      { name: 'from', label: 'Sender contains (optional filter)' },
      { name: 'subject', label: 'Subject contains (optional filter)' },
    ],
    outputs: ['from', 'subject', 'body', 'date'],
    outputHints: {
      from: 'sender address',
      subject: 'mail subject',
      body: 'mail text',
      date: 'date received, UTC',
    },
  },
  {
    type: 'ai_prompt',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'ai',
    icon: 'bpmn-icon-service-task',
    title: 'AI prompt',
    fields: ['timeoutSec'],
    inputs: [
      { name: 'system', label: 'System prompt (optional: role and rules)', rows: 3 },
      { name: 'prompt', label: 'Prompt (the question or task)', rows: 8 },
    ],
    outputs: ['reply'],
    outputHints: { reply: 'the answer of the AI' },
    kv: true,
  },
  {
    type: 'http_request',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'http',
    icon: 'runner-icon-http',
    title: 'HTTP request',
    fields: ['timeoutSec', 'authSecret', 'authHeader', 'authPrefix'],
    inputs: [
      { name: 'url', label: 'URL to call' },
      { name: 'method', label: 'HTTP method (default GET)' },
      { name: 'headers', label: 'Request headers (one Name: value per line)', rows: 3 },
      { name: 'body', label: 'Request body', rows: 5 },
    ],
    outputs: ['status', 'body'],
    outputHints: { status: 'HTTP status code', body: 'response body text' },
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
    inputs: [{ name: 'value', label: 'Text to transform' }],
    outputs: ['result'],
    outputHints: { result: 'the changed text' },
  },
  {
    type: 'wait',
    bpmnType: 'bpmn:ServiceTask',
    kind: 'wait',
    icon: 'bpmn-icon-intermediate-event-catch-timer',
    title: 'Wait (seconds or until a time)',
    fields: [],
    inputs: [
      { name: 'seconds', label: 'Seconds to wait (max 3600; set this or Until)' },
      { name: 'until', label: 'Until HH:MM (server time, next occurrence, max 1 h away)' },
    ],
    outputs: ['waitedSec'],
    outputHints: { waitedSec: 'seconds waited' },
  },
];

/** Whether elements of this type have parameters, mapped in runner:io. */
export function hasParams(def: RunnerTypeDef): boolean {
  return def.inputs.length + def.outputs.length > 0 || !!(def.extraInputs || def.extraOutputs);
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
  const event = eventDefinition(bo)?.$type;
  return RUNNER_TYPES.find(
    (t) => t.bpmnType === bo.$type && t.kind === kind && t.eventDefinition === event,
  );
}

/** Event definitions that pick our type of a start event; one that is not ours leaves it a plain start. */
const EVENT_DEFINITIONS = new Set<string | undefined>(RUNNER_TYPES.map((t) => t.eventDefinition));

/** The event definition of a start event that picks its type: a timer or a message. */
function eventDefinition<T extends BusinessObject>(bo: T): T | undefined {
  if (bo.$type !== 'bpmn:StartEvent') return undefined;
  return (bo.get('eventDefinitions') as T[] | undefined)?.find((d) =>
    EVENT_DEFINITIONS.has(d.$type),
  );
}

/** The bpmn:TimerEventDefinition of a timer start, which holds its schedule in timeCycle. */
export function timerDefinition<T extends BusinessObject>(bo: T): T | undefined {
  const def = eventDefinition(bo);
  return def?.$type === 'bpmn:TimerEventDefinition' ? def : undefined;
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
