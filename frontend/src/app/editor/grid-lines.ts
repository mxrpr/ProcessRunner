// bpmn-js module: a line grid behind the diagram (fine lines every 10px = the snap step, bold every 50px).
// Same approach as diagram-js-grid (an SVG pattern on a large rect kept centred on the viewbox), but with lines.
import { SPACING } from 'diagram-js/lib/features/grid-snapping/GridUtil';

const MAJOR = SPACING * 5;
const SIZE = 100000;
const SVG = 'http://www.w3.org/2000/svg';

function el(name: string, attrs: Record<string, string | number>): SVGElement {
  const e = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  return e;
}

/** Path for the lines of one MAJOR-sized tile: x/y offsets of `step` inside the tile. */
export function tilePath(step: number, tile: number, skipFirst: boolean): string {
  let d = '';
  for (let o = skipFirst ? step : 0; o < tile; o += step) d += `M${o} 0V${tile}M0 ${o}H${tile}`;
  return d;
}

class GridLines {
  static $inject = ['canvas', 'eventBus'];
  private rect!: SVGElement;

  constructor(
    private canvas: any,
    eventBus: any,
  ) {
    eventBus.on('diagram.init', () => this.init());
    eventBus.on(
      'canvas.viewbox.changed',
      (e: { viewbox: { x: number; y: number; width: number; height: number } }) =>
        this.center(e.viewbox),
    );
  }

  private init() {
    const svg: SVGSVGElement = this.canvas._svg;
    const defs = svg.querySelector('defs') ?? svg.appendChild(el('defs', {}));
    const id = 'runner-grid-' + Math.trunc(Math.random() * 1e6);
    const pattern = el('pattern', {
      id,
      width: MAJOR,
      height: MAJOR,
      patternUnits: 'userSpaceOnUse',
    });
    pattern.append(
      el('path', { d: tilePath(SPACING, MAJOR, true), class: 'runner-grid-minor', fill: 'none' }),
      el('path', { d: tilePath(MAJOR, MAJOR, false), class: 'runner-grid-major', fill: 'none' }),
    );
    defs.append(pattern);
    this.rect = el('rect', { width: SIZE, height: SIZE, fill: `url(#${id})` });
    this.canvas.getLayer('runner-grid', -2).append(this.rect);
    this.center(this.canvas.viewbox());
  }

  /** Keeps the finite rect around the visible area; snapping to MAJOR keeps the lines in place. */
  private center(vb: { x: number; y: number; width: number; height: number }) {
    if (!this.rect) return;
    const q = (v: number) => Math.round(v / MAJOR) * MAJOR;
    this.rect.setAttribute('x', String(q(vb.x + vb.width / 2) - SIZE / 2));
    this.rect.setAttribute('y', String(q(vb.y + vb.height / 2) - SIZE / 2));
  }
}

export const gridLinesModule = {
  __init__: ['runnerGridLines'],
  runnerGridLines: ['type', GridLines],
};
