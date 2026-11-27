// bpmn-js module: our ServiceTask and ExclusiveGateway kinds get their own icon on the canvas. bpmn-js draws a gear
// on every ServiceTask, and an X on an exclusive gateway only when its di has isMarkerVisible (set for new gateways,
// unset in imported XML), so kinds would otherwise look alike. ai (the gear) and all other elements keep the default rendering.
import { getStrokeColor } from 'bpmn-js/lib/draw/BpmnRenderUtil';
import BaseRenderer from 'diagram-js/lib/draw/BaseRenderer';
import { RunnerTypeDef, runnerTypeOf } from './runner-types';

type Kind = NonNullable<RunnerTypeDef['kind']>;
type TaskKind = Exclude<Kind, 'ai' | 'if' | 'else' | 'switch'>;

const SVG = 'http://www.w3.org/2000/svg';
const ICON_SIZE = 18;

/** Code points of bpmn-font glyphs, the font of the palette icons: from the `.bpmn-icon-<name>:before { content }`
 * rules in node_modules/bpmn-js/dist/assets/bpmn-font/css/bpmn.css. */
const GLYPHS = {
  dataObject: '\ue84b', // bpmn-icon-data-object
  screwWrench: '\ue8db', // bpmn-icon-screw-wrench
  timer: '\ue824', // bpmn-icon-intermediate-event-catch-timer
  loop: '\ue809', // bpmn-icon-loop-marker
  sequentialMi: '\ue816', // bpmn-icon-sequential-mi-marker
};

/** Top-left icon per task kind; null is the globe drawn as paths (bpmn-font has no globe; the palette's
 * runner-icon-http in styles.css draws the same globe). */
const TASK_ICONS: Record<TaskKind, string | null> = {
  http: null,
  set: GLYPHS.dataObject,
  transform: GLYPHS.screwWrench,
  wait: GLYPHS.timer,
  foreach: GLYPHS.loop,
};

function el(name: string, attrs: Record<string, string | number>, text?: string): SVGElement {
  const e = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  if (text) e.textContent = text;
  return e;
}

function glyph(code: string, x: number, y: number, color: string): SVGElement {
  // y is the text baseline; the glyphs end a little above it.
  return el(
    'text',
    {
      x,
      y,
      fill: color,
      class: 'runner-icon',
      style: `font-family: bpmn; font-size: ${ICON_SIZE}px`,
    },
    code,
  );
}

/** Globe in an 18px box at (x, y): outline, meridian and two parallels. */
function globe(x: number, y: number, color: string): SVGElement {
  const r = ICON_SIZE / 2 - 1;
  const cx = x + ICON_SIZE / 2;
  const cy = y + ICON_SIZE / 2;
  const d =
    `M${cx - r} ${cy}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0z` +
    `M${cx} ${cy - r}a${r / 2} ${r} 0 1 0 0 ${2 * r}a${r / 2} ${r} 0 1 0 0 ${-2 * r}z` +
    `M${cx - r} ${cy}h${2 * r}M${cx - r * 0.85} ${cy - r / 2}h${1.7 * r}M${cx - r * 0.85} ${cy + r / 2}h${1.7 * r}`;
  return el('path', {
    d,
    fill: 'none',
    stroke: color,
    'stroke-width': 1.5,
    class: 'runner-icon-globe',
  });
}

/** Our kind of a shape this renderer draws; labels share their element's business object but are not ours. ai is
 * left to bpmn-js: its ServiceTask gear is ai's icon, as on the palette (bpmn-icon-service-task). */
export function renderedKind(element: any): Exclude<Kind, 'ai'> | undefined {
  if (element?.type === 'label') return undefined;
  const kind = runnerTypeOf(element?.businessObject)?.kind;
  return kind === 'ai' ? undefined : kind;
}

class RunnerRenderer extends BaseRenderer {
  static $inject = ['eventBus', 'bpmnRenderer', 'pathMap', 'config.bpmnRenderer'];

  constructor(
    eventBus: any,
    private bpmnRenderer: any,
    private pathMap: any,
    private config: { defaultStrokeColor?: string } | undefined,
  ) {
    // Above BpmnRenderer's default priority (1000), so we draw our kinds first.
    super(eventBus, 1500);
  }

  override canRender(element: any): boolean {
    return !!renderedKind(element);
  }

  override drawShape(
    parentGfx: SVGElement,
    element: any,
    attrs: { stroke?: string } = {},
  ): SVGElement {
    const kind = renderedKind(element);
    const color = getStrokeColor(element, this.config?.defaultStrokeColor, attrs.stroke);
    if (!kind) return this.bpmnRenderer.drawShape(parentGfx, element, attrs);
    const handlers = this.bpmnRenderer.handlers;
    if (kind === 'if' || kind === 'else' || kind === 'switch') {
      const gfx = handlers['bpmn:Gateway'](parentGfx, element, attrs);
      if (kind === 'if') parentGfx.append(this.exclusiveMarker(element, color));
      if (kind === 'switch') parentGfx.append(switchMarker(element, color));
      return gfx;
    }
    // The plain task: rounded rect and label, without the ServiceTask gear.
    const gfx = handlers['bpmn:Task'](parentGfx, element, attrs);
    const icon = TASK_ICONS[kind];
    parentGfx.append(icon ? glyph(icon, 5, 2 + ICON_SIZE, color) : globe(5, 5, color));
    if (kind === 'foreach') {
      // The BPMN sequential multi-instance marker at the bottom centre, where bpmn-js puts it.
      const x = element.width / 2 - ICON_SIZE / 2;
      parentGfx.append(glyph(GLYPHS.sequentialMi, x, element.height - 2, color));
    }
    return gfx;
  }

  override getShapePath(shape: any): string {
    return this.bpmnRenderer.getShapePath(shape);
  }

  /** The standard X of an exclusive gateway, as bpmn-js draws it when isMarkerVisible is set. */
  private exclusiveMarker(element: any, color: string): SVGElement {
    const d = this.pathMap.getScaledPath('GATEWAY_EXCLUSIVE', {
      xScaleFactor: 0.4,
      yScaleFactor: 0.4,
      containerWidth: element.width,
      containerHeight: element.height,
      position: { mx: 0.32, my: 0.3 },
    });
    return el('path', {
      d,
      fill: color,
      stroke: color,
      'stroke-width': 1,
      class: 'runner-marker-if',
    });
  }
}

/** Three short horizontal lines ("≡") in the middle of the diamond, for switch. */
function switchMarker(element: any, color: string): SVGElement {
  const cx = element.width / 2;
  const cy = element.height / 2;
  const w = element.width * 0.36;
  const gap = element.height * 0.14;
  let d = '';
  for (const y of [cy - gap, cy, cy + gap]) d += `M${cx - w / 2} ${y}h${w}`;
  return el('path', {
    d,
    fill: 'none',
    stroke: color,
    'stroke-width': 2.5,
    class: 'runner-marker-switch',
  });
}

export const runnerRendererModule = {
  __init__: ['runnerRenderer'],
  runnerRenderer: ['type', RunnerRenderer],
};
