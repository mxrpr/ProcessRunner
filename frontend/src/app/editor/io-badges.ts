// bpmn-js module: under each runner element a badge with what it reads and writes ("in: …", "out: …"), and
// dashed data-flow lines from the element that writes a data key to each element that reads it (data-flow.ts).
// Both are rebuilt after every command (edit, undo, redo) and on refresh().
import { badgeLines, Box, DataEdge, dataEdges, dataUse, flowPath, shortList } from './data-flow';

const SVG = 'http://www.w3.org/2000/svg';

function svg(name: string, attrs: Record<string, string | number>): SVGElement {
  const e = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  return e;
}

/** The badge as DOM with textContent, so data key names cannot inject markup. */
function badge(lines: string[]): HTMLElement {
  const box = document.createElement('div');
  box.className = 'runner-io-badge';
  for (const line of lines) {
    const row = document.createElement('div');
    row.textContent = line;
    box.append(row);
  }
  return box;
}

export class DataFlowView {
  static $inject = ['eventBus', 'canvas', 'overlays', 'elementRegistry'];
  private layer?: SVGElement;
  private markerId = '';
  private linesOn = true;

  constructor(
    eventBus: any,
    private canvas: any,
    private overlays: any,
    private registry: any,
  ) {
    eventBus.on('diagram.init', () => this.init());
    eventBus.on('commandStack.changed', () => this.refresh());
  }

  private init() {
    const root: SVGSVGElement = this.canvas._svg;
    const defs = root.querySelector('defs') ?? root.appendChild(svg('defs', {}));
    this.markerId = 'runner-dataflow-arrow-' + Math.trunc(Math.random() * 1e6);
    const marker = svg('marker', {
      id: this.markerId,
      class: 'runner-dataflow-arrow',
      viewBox: '0 0 10 10',
      refX: 9,
      refY: 5,
      markerWidth: 6,
      markerHeight: 6,
      orient: 'auto',
    });
    marker.append(svg('path', { d: 'M0 0L10 5L0 10z' }));
    defs.append(marker);
    // Below the shapes (the grid is at -2), so a line never covers an element's text.
    this.layer = this.canvas.getLayer('runner-dataflow', -1);
  }

  /** Shows or hides the data-flow lines; the badges stay. */
  showLines(on: boolean) {
    this.linesOn = on;
    this.layer?.setAttribute('display', on ? 'inline' : 'none');
  }

  /** Rebuilds the badges and lines from the diagram, e.g. after the import or a conversion outside commands. */
  refresh() {
    this.overlays.remove({ type: 'runner-io' });
    const shapes = this.registry.filter((e: any) => !e.waypoints && !e.labelTarget);
    const byId = new Map<string, any>(shapes.map((s: any) => [s.id, s]));
    for (const el of shapes) {
      const lines = badgeLines(el.businessObject);
      if (lines.length)
        this.overlays.add(el, 'runner-io', { position: this.below(el), html: badge(lines) });
    }
    const uses = shapes.map((s: any) => ({ id: s.id as string, use: dataUse(s.businessObject) }));
    this.draw(dataEdges(uses), (id) => byId.get(id));
  }

  /** Under the element, or under its external label (events, gateways) when it has one. */
  private below(el: any) {
    const label = el.label;
    if (!label || !el.businessObject.name) return { bottom: -4, left: 0 };
    return { top: label.y + label.height - el.y + 2, left: label.x - el.x };
  }

  private draw(edges: DataEdge[], box: (id: string) => Box | undefined) {
    if (!this.layer) return;
    this.layer.replaceChildren();
    for (const e of edges) {
      const a = box(e.from);
      const b = box(e.to);
      if (!a || !b) continue;
      const p = flowPath(a, b);
      const g = svg('g', { class: 'runner-dataflow' });
      g.append(
        svg('path', {
          d: p.d,
          class: 'runner-dataflow-line',
          'marker-end': `url(#${this.markerId})`,
        }),
      );
      const text = svg('text', { x: p.x, y: p.y, class: 'runner-dataflow-label' });
      text.textContent = shortList(e.keys);
      g.append(text);
      this.layer.append(g);
    }
    this.showLines(this.linesOn);
  }
}

export const ioBadgesModule = {
  __init__: ['runnerDataFlow'],
  runnerDataFlow: ['type', DataFlowView],
};
