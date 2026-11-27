// The branches of a switch gateway: its outgoing sequence flows with runner:condition and runner:order, and the
// gateway's standard BPMN default flow (README "Elements"; the backend's checkSwitch has the same order).
import { ModdleElement } from './runner-io';

export interface Branch {
  flow: ModdleElement;
  id: string;
  name: string;
  condition: string;
  order: string;
  isDefault: boolean;
}

/** The switch gateway a sequence flow leaves, or undefined. */
export function switchOf(flow: ModdleElement): ModdleElement | undefined {
  if (flow.$type !== 'bpmn:SequenceFlow') return undefined;
  const source = flow.get('sourceRef') as ModdleElement | undefined;
  const isSwitch =
    source?.$type === 'bpmn:ExclusiveGateway' && source.get('runner:kind') === 'switch';
  return isSwitch ? source : undefined;
}

/** The outgoing flows of a switch in evaluation order: by order (unset is 0; ties in document order), the default
 * last. Flows are found by sourceRef, as the backend does: XML without <bpmn:outgoing> refs has no outgoing list. */
export function branches(gateway: ModdleElement): Branch[] {
  const def = gateway.get('default');
  const flows = ((gateway.$parent?.get('flowElements') ?? []) as ModdleElement[]).filter(
    (f) => f.$type === 'bpmn:SequenceFlow' && f.get('sourceRef') === gateway,
  );
  const rank = (b: Branch) => (b.isDefault ? 1 : 0);
  return flows
    .map((flow) => ({
      flow,
      id: flow.get('id') ?? '',
      name: flow.get('name') ?? '',
      condition: flow.get('runner:condition') ?? '',
      order: flow.get('runner:order') ?? '',
      isDefault: flow === def,
    }))
    .sort((a, b) => rank(a) - rank(b) || orderOf(a) - orderOf(b)); // stable: ties keep document order
}

/** A branch's order as a number; a value the backend would reject sorts as 0. */
function orderOf(b: Branch): number {
  return Number.parseInt(b.order, 10) || 0;
}

/** Flow properties for a new condition. While the flow has no name of its own (none, or the old condition),
 * the condition is also its label. An empty condition removes both. */
export function conditionProps(b: Branch, condition: string): Record<string, string | undefined> {
  const props: Record<string, string | undefined> = { 'runner:condition': condition || undefined };
  if (!b.name || b.name === b.condition) props['name'] = condition || undefined;
  return props;
}
