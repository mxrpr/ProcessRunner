import Modeler from 'bpmn-js/lib/Modeler';
import runnerModdle from '../../assets/runner-moddle.json';
import { renderedKind, runnerRendererModule } from './runner-renderer';

// jsdom has no SVG layout or transforms, so a diagram cannot be imported here. The test takes the Modeler's
// services and fires `render.shape` itself, which is how the canvas asks the renderers to draw (highest priority first).
describe('runnerRendererModule', () => {
  let modeler: Modeler;
  const svc = (name: string) => modeler.get<any>(name);

  beforeAll(() => {
    // Label text measuring only needs a box.
    (SVGElement.prototype as any).getBBox ??= () => ({ x: 0, y: 0, width: 10, height: 10 });
  });

  beforeEach(() => {
    modeler = new Modeler({
      additionalModules: [runnerRendererModule],
      moddleExtensions: { runner: runnerModdle },
    });
  });

  afterEach(() => modeler.destroy());

  function shape(type: string, kind?: string, props: Record<string, unknown> = {}) {
    const businessObject = svc('bpmnFactory').create(type, props);
    if (kind) businessObject.set('runner:kind', kind);
    return svc('elementFactory').createShape({ type, businessObject });
  }

  function render(element: any): SVGElement {
    const gfx = document.createElementNS('http://www.w3.org/2000/svg', 'g');
    svc('eventBus').fire('render.shape', { gfx, element });
    return gfx;
  }

  const icons = (gfx: SVGElement) =>
    [...gfx.querySelectorAll('text.runner-icon')].map((t) => t.textContent);

  it('takes all our element types, and leaves other elements and labels to bpmn-js', () => {
    const renderer = svc('runnerRenderer');
    const ours = [
      shape('bpmn:StartEvent'),
      shape('bpmn:EndEvent'),
      shape('bpmn:SendTask'),
      shape('bpmn:ReceiveTask'),
      shape('bpmn:ScriptTask'),
      shape('bpmn:CallActivity'),
      shape('bpmn:ServiceTask', 'ai'),
      ...['http', 'set', 'transform', 'wait', 'foreach'].map((k) => shape('bpmn:ServiceTask', k)),
      ...['if', 'else', 'switch'].map((k) => shape('bpmn:ExclusiveGateway', k)),
    ];
    for (const el of ours) expect(renderer.canRender(el)).toBe(true);
    const others = [
      shape('bpmn:Task'),
      shape('bpmn:ServiceTask'),
      shape('bpmn:ServiceTask', 'if'),
      shape('bpmn:ServiceTask', 'loop'),
      shape('bpmn:ExclusiveGateway'),
      shape('bpmn:ExclusiveGateway', 'wait'),
      shape('bpmn:IntermediateThrowEvent'),
    ];
    for (const el of others) expect(renderer.canRender(el)).toBe(false);
    // A gateway's external label shares its business object but stays a normal label.
    const gateway = shape('bpmn:ExclusiveGateway', 'if');
    expect(renderedKind(gateway)).toBe('if');
    expect(renderer.canRender({ type: 'label', businessObject: gateway.businessObject })).toBe(
      false,
    );
  });

  it('draws the type icon instead of the ServiceTask gear, and keeps the label', () => {
    const plain = render(shape('bpmn:ServiceTask', undefined, { name: 'x' }));
    const set = render(shape('bpmn:ServiceTask', 'set', { name: 'Price' }));
    // bpmn-js's own ServiceTask draws its gear as paths; ours is a plain task (one rect) plus the glyph.
    expect(plain.querySelectorAll('path').length).toBeGreaterThan(0);
    expect(set.querySelectorAll('path').length).toBe(0);
    expect(set.querySelectorAll('rect').length).toBe(1);
    expect(set.querySelector('.djs-label')?.textContent).toBe('Price');
    // ai keeps the standard gear.
    const ai = render(shape('bpmn:ServiceTask', 'ai'));
    expect(ai.querySelectorAll('path').length).toBe(plain.querySelectorAll('path').length);
    expect(icons(ai)).toEqual([]);
    expect(icons(render(shape('bpmn:ServiceTask', 'set')))).toEqual(['\ue84b']);
    expect(icons(render(shape('bpmn:ServiceTask', 'transform')))).toEqual(['\ue8db']);
    expect(icons(render(shape('bpmn:ServiceTask', 'wait')))).toEqual(['\ue824']);
    expect(icons(render(shape('bpmn:ServiceTask', 'foreach')))).toEqual(['\ue809', '\ue816']);
    const http = render(shape('bpmn:ServiceTask', 'http'));
    expect(icons(http)).toEqual([]);
    expect(http.querySelectorAll('.runner-icon-globe').length).toBe(1);
    expect(icons(plain)).toEqual([]);
  });

  it('puts the for-each marker at the bottom centre', () => {
    const el = shape('bpmn:ServiceTask', 'foreach');
    const marker = render(el).querySelectorAll('text.runner-icon')[1];
    expect([el.width, el.height]).toEqual([100, 80]);
    expect(marker.getAttribute('x')).toBe('41');
    expect(marker.getAttribute('y')).toBe('78');
  });

  it('marks if with an X, switch with three lines and else with nothing, whatever isMarkerVisible says', () => {
    // bpmn-js sets isMarkerVisible on new exclusive gateways; imported ones often lack it.
    const gateway = (kind: string | undefined, visible: boolean) => {
      const el = shape('bpmn:ExclusiveGateway', kind);
      el.di.isMarkerVisible = visible;
      return render(el);
    };
    for (const visible of [true, false]) {
      const ifGfx = gateway('if', visible);
      expect(ifGfx.querySelectorAll('path').length).toBe(1);
      expect(ifGfx.querySelector('.runner-marker-if')).not.toBeNull();
      expect(gateway('else', visible).querySelectorAll('path').length).toBe(0);
      const sw = gateway('switch', visible);
      expect(sw.querySelectorAll('path').length).toBe(1);
      expect(sw.querySelector('.runner-marker-switch')?.getAttribute('d')).toBe(
        'M16 18h18M16 25h18M16 32h18',
      );
    }
    // A gateway without our kind keeps bpmn-js's behaviour.
    expect(gateway(undefined, true).querySelectorAll('path').length).toBe(1);
    expect(gateway(undefined, true).querySelector('.runner-marker-if')).toBeNull();
    expect(gateway(undefined, false).querySelectorAll('path').length).toBe(0);
  });

  it('colours the icon like the outline: the di border colour, else the style stroke', () => {
    const red = shape('bpmn:ServiceTask', 'wait');
    red.di.set('color:border-color', '#ff0000');
    expect(render(red).querySelector('text.runner-icon')?.getAttribute('fill')).toBe('#ff0000');
    // jsdom reports the shape's style as rgb.
    const gfx = render(shape('bpmn:ServiceTask', 'set'));
    expect(gfx.querySelector('rect')?.style.stroke).toBe('rgb(47, 109, 179)');
    expect(gfx.querySelector('text.runner-icon')?.getAttribute('fill')).toBe('#2f6db3');
  });

  it('fills the main shape with the style gradient and a shadow, and keeps markers flat', () => {
    const send = render(shape('bpmn:SendTask', undefined, { name: 'Mail' }));
    const rect = send.querySelector('rect')!;
    expect(rect.style.fill).toMatch(/^url\("?#runner-style-\d+-integration"?\)$/);
    expect(rect.getAttribute('filter')).toMatch(/^url\(#runner-style-\d+-shadow\)$/);
    expect(rect.style.stroke).toBe('rgb(31, 127, 128)');
    // The envelope keeps bpmn-js's colours (a stroke-filled envelope with fill-coloured lines), without the shadow.
    const envelope = send.querySelector('path')!;
    expect(envelope.style.fill).toBe('rgb(31, 127, 128)');
    expect(envelope.style.stroke).toBe('rgb(241, 250, 250)');
    expect(envelope.getAttribute('filter')).toBeNull();
    // The label keeps bpmn-js's default near-black, not the stroke colour.
    expect(send.querySelector<SVGElement>('.djs-label')?.style.fill).toBe('rgb(34, 36, 42)');
    // Events and gateways: the circle and the diamond.
    const start = render(shape('bpmn:StartEvent')).querySelector('circle')!;
    expect(start.style.fill).toMatch(/-start"?\)$/);
    // A webhook start: bpmn-js's message start (circle and envelope) in the start colours.
    const message = svc('bpmnFactory').create('bpmn:MessageEventDefinition');
    const hook = render(shape('bpmn:StartEvent', undefined, { eventDefinitions: [message] }));
    expect(hook.querySelector('circle')!.style.fill).toMatch(/-start"?\)$/);
    expect(hook.querySelector('path')!.style.stroke).toBe('rgb(47, 138, 87)');
    const stop = render(shape('bpmn:EndEvent')).querySelector('circle')!;
    expect(stop.style.fill).toMatch(/-stop"?\)$/);
    expect(stop.style.stroke).toBe('rgb(194, 65, 47)');
    const gw = render(shape('bpmn:ExclusiveGateway', 'switch')).querySelector('polygon')!;
    expect(gw.style.fill).toMatch(/-decision"?\)$/);
    expect(gw.getAttribute('filter')).toMatch(/-shadow\)$/);
  });

  it('adds the shadow filter and one gradient per style to the canvas defs', () => {
    const defs = svc('canvas')._svg.querySelector('defs')!;
    const ids = [...defs.querySelectorAll('linearGradient')].map((g) => g.id.replace(/^.*-/, ''));
    expect(ids).toEqual([
      'start',
      'stop',
      'decision',
      'data',
      'integration',
      'ai',
      'process',
      'script',
    ]);
    const stops = defs.querySelectorAll('[id$="-ai"] stop');
    expect([...stops].map((s) => s.getAttribute('stop-color'))).toEqual(['#faf5fe', '#ece0f7']);
    expect(defs.querySelector('filter feDropShadow')?.getAttribute('dy')).toBe('2');
  });

  it('uses the di colours instead of the style, flat, with the label in the di border colour', () => {
    const el = shape('bpmn:ScriptTask', undefined, { name: 'Run' });
    el.di.set('bioc:fill', '#ffff00');
    el.di.set('bioc:stroke', '#0000ff');
    const gfx = render(el);
    const rect = gfx.querySelector('rect')!;
    expect(rect.style.fill).toBe('rgb(255, 255, 0)');
    expect(rect.style.stroke).toBe('rgb(0, 0, 255)');
    expect(rect.getAttribute('filter')).toMatch(/-shadow\)$/);
    // bpmn-js's own rule: a label without its own colour takes the border colour.
    expect(gfx.querySelector<SVGElement>('.djs-label')?.style.fill).toBe('rgb(0, 0, 255)');
    // The color: namespace (bpmn-js's colour picker) works the same, a fill alone keeps the style stroke.
    const blue = shape('bpmn:ServiceTask', 'http');
    blue.di.set('color:background-color', '#00ffff');
    const httpRect = render(blue).querySelector('rect')!;
    expect(httpRect.style.fill).toBe('rgb(0, 255, 255)');
    expect(httpRect.style.stroke).toBe('rgb(31, 127, 128)');
  });

  it('keeps the colours a caller passes, as bpmn-js does', () => {
    const gfx = document.createElementNS('http://www.w3.org/2000/svg', 'g');
    const el = shape('bpmn:ReceiveTask', undefined, { name: 'Inbox' });
    const main = svc('runnerRenderer').drawShape(gfx, el, { fill: '#123456', stroke: '#654321' });
    expect(main.style.fill).toBe('rgb(18, 52, 86)');
    expect(main.style.stroke).toBe('rgb(101, 67, 33)');
    expect(gfx.querySelector<SVGElement>('.djs-label')?.style.fill).toBe('rgb(101, 67, 33)');
  });

  it('draws from the current runner:kind on every render', () => {
    const el = shape('bpmn:ServiceTask', 'set');
    expect(icons(render(el))).toEqual(['\ue84b']);
    el.businessObject.set('runner:kind', 'wait');
    expect(icons(render(el))).toEqual(['\ue824']);
    el.businessObject.set('runner:kind', undefined);
    expect(svc('runnerRenderer').canRender(el)).toBe(false);
    expect(icons(render(el))).toEqual([]);
  });

  it('delegates the shape path, so connections dock on the rounded rect and diamond', () => {
    const renderer = svc('runnerRenderer');
    const gw = shape('bpmn:ExclusiveGateway', 'switch');
    Object.assign(gw, { x: 300, y: 200 });
    expect(renderer.getShapePath(gw)).toBe('M325,200l25,25l-25,25l-25,-25z');
    const task = shape('bpmn:ServiceTask', 'wait');
    expect(renderer.getShapePath(task)).toBe(svc('bpmnRenderer').getShapePath(task));
  });
});
