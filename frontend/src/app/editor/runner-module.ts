// bpmn-js module: palette and context pad limited to our element types.
// diagram-js services are untyped (`any`) in bpmn-js's own typings, so they are typed loosely here too.
import { is } from 'bpmn-js/lib/util/ModelUtil';
import { entryHtml } from './element-style';
import { hasParams, RUNNER_TYPES, RunnerTypeDef, runnerTypeOf } from './runner-types';

/** Modeler config key `runner`: editors may not save bash/pwsh steps, so they do not get the tool. */
export interface RunnerConfig {
  allowScript: boolean;
  /** Opens the data mapping of a runner element: its context pad entry "Map data" and a double-click on it. */
  mapData?: (element: any) => void;
}

/** Whether the element is one of our types, so it has a data mapping (not a label, flow or comment). */
function mapsData(element: any): boolean {
  return element.type !== 'label' && !!runnerTypeOf(element.businessObject);
}

function allowedTypes(config: RunnerConfig | undefined): RunnerTypeDef[] {
  return RUNNER_TYPES.filter((t) => t.type !== 'run_bash_ps' || config?.allowScript);
}

/** Creates the shape for one of our types; kinded types get runner:kind and a visible label, a timer or webhook
 * start its event definition (the schedule is set in the panel), scripts default to bash, elements with parameters
 * an empty runner:io. */
export function createShape(elementFactory: any, bpmnFactory: any, def: RunnerTypeDef) {
  const businessObject = bpmnFactory.create(def.bpmnType);
  if (def.kind) {
    businessObject.set('runner:kind', def.kind);
    businessObject.name = def.kind;
  }
  if (def.eventDefinition) {
    const event = bpmnFactory.create(def.eventDefinition);
    event.$parent = businessObject;
    businessObject.eventDefinitions = [event];
  }
  if (def.type === 'run_bash_ps') businessObject.set('runner:shell', 'bash');
  // An empty runner:io marks the new form: nothing is saved until the user maps it.
  if (hasParams(def)) {
    const io = bpmnFactory.create('runner:Io');
    const ext = bpmnFactory.create('bpmn:ExtensionElements', { values: [io] });
    io.$parent = ext;
    ext.$parent = businessObject;
    businessObject.extensionElements = ext;
  }
  return elementFactory.createShape({ type: def.bpmnType, businessObject });
}

class RunnerPaletteProvider {
  static $inject = [
    'palette',
    'create',
    'elementFactory',
    'bpmnFactory',
    'handTool',
    'globalConnect',
    'config.runner',
  ];

  constructor(
    palette: any,
    private create: any,
    private elementFactory: any,
    private bpmnFactory: any,
    private handTool: any,
    private globalConnect: any,
    private config: RunnerConfig | undefined,
  ) {
    palette.registerProvider(this);
  }

  getPaletteEntries() {
    const entries: Record<string, unknown> = {
      'hand-tool': {
        group: 'tools',
        className: 'bpmn-icon-hand-tool',
        title: 'Hand tool',
        action: { click: (e: Event) => this.handTool.activateHand(e) },
      },
      'global-connect-tool': {
        group: 'tools',
        className: 'bpmn-icon-connection-multi',
        title: 'Connect',
        action: { click: (e: Event) => this.globalConnect.start(e) },
      },
    };
    for (const def of allowedTypes(this.config)) {
      const start = (e: Event) =>
        this.create.start(e, createShape(this.elementFactory, this.bpmnFactory, def));
      entries['create.' + def.type] = {
        group: 'runner',
        html: entryHtml(def.type),
        className: def.icon,
        title: def.title,
        action: { dragstart: start, click: start },
      };
    }
    // A comment is a plain bpmn:TextAnnotation: the engine ignores it, bpmn-js draws and edits it.
    const comment = (e: Event) =>
      this.create.start(e, this.elementFactory.createShape({ type: 'bpmn:TextAnnotation' }));
    entries['create.comment'] = {
      group: 'artifact',
      className: 'bpmn-icon-text-annotation',
      title: 'Comment',
      action: { dragstart: comment, click: comment },
    };
    return entries;
  }
}

class RunnerContextPadProvider {
  static $inject = [
    'contextPad',
    'create',
    'elementFactory',
    'bpmnFactory',
    'autoPlace',
    'eventBus',
    'config.runner',
  ];

  constructor(
    contextPad: any,
    private create: any,
    private elementFactory: any,
    private bpmnFactory: any,
    private autoPlace: any,
    eventBus: any,
    private config: RunnerConfig | undefined,
  ) {
    // Lower priority than the default provider (1000) so we run after it and can trim its entries.
    contextPad.registerProvider(500, this);
    // Before bpmn-js's label editing (1000): a double-click on a runner shape opens its mapping instead of editing
    // its name; on an external label (events, gateways) it still edits the name. Task names: the E key.
    eventBus.on('element.dblclick', 1500, (e: { element: any }) => {
      if (!this.config?.mapData || !mapsData(e.element)) return;
      this.config.mapData(e.element);
      return false;
    });
  }

  getContextPadEntries(element: any) {
    return (entries: Record<string, unknown>) => {
      const kept: Record<string, unknown> = {};
      for (const key of ['connect', 'delete']) {
        if (entries[key]) kept[key] = entries[key];
      }
      const mapData = this.config?.mapData;
      if (mapData && mapsData(element)) {
        kept['runner-map-data'] = {
          group: 'edit',
          className: 'bpmn-icon-data-input',
          title: 'Map data',
          action: { click: () => mapData(element) },
        };
      }
      if (
        element.type === 'label' ||
        !is(element, 'bpmn:FlowNode') ||
        is(element, 'bpmn:EndEvent')
      ) {
        return kept;
      }
      for (const def of allowedTypes(this.config).filter((t) => t.bpmnType !== 'bpmn:StartEvent')) {
        const shape = () => createShape(this.elementFactory, this.bpmnFactory, def);
        kept['append.' + def.type] = {
          group: 'model',
          html: entryHtml(def.type),
          className: def.icon,
          title: 'Append ' + def.title,
          action: {
            click: () => this.autoPlace.append(element, shape()),
            dragstart: (e: Event) => this.create.start(e, shape(), { source: element }),
          },
        };
      }
      return kept;
    };
  }
}

export const runnerModule = {
  __init__: ['paletteProvider', 'runnerContextPadProvider'],
  // Replacing the built-in `paletteProvider` drops all default palette entries.
  paletteProvider: ['type', RunnerPaletteProvider],
  runnerContextPadProvider: ['type', RunnerContextPadProvider],
};
