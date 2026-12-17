import { fieldManagers, k4allOwns } from './ownership';
import { Obj } from './types';

// The gateway's Deployment as k4all's operator applies its Helm release: the
// server flags (container args) are k4all's; a later kubectl edit of
// something else is not.
const deployment: Obj = {
  apiVersion: 'apps/v1',
  kind: 'Deployment',
  metadata: {
    name: 'cloister',
    namespace: 'cloister',
    managedFields: [
      {
        manager: 'k4all-operator',
        operation: 'Apply',
        fieldsType: 'FieldsV1',
        fieldsV1: { 'f:spec': { 'f:template': { 'f:spec': { 'f:containers': { 'k:{"name":"cloister"}': { '.': {}, 'f:args': {} } } } } } },
      },
      { manager: 'kubectl-edit', operation: 'Update', fieldsType: 'FieldsV1', fieldsV1: { 'f:spec': { 'f:replicas': {} } } },
    ],
  },
  spec: { replicas: 1, template: { spec: { containers: [{ name: 'cloister', args: ['server'] }] } } },
};

describe('ownership (shared with Hangar and Cairn)', () => {
  it("k4all owns the server's args on k4all only", () => {
    const args = ['spec', 'template', 'spec', 'containers', 'k:{"name":"cloister"}', 'args'];
    expect(k4allOwns(deployment, args, true)).toBe(true);
    expect(k4allOwns(deployment, args, false)).toBe(false);
    expect(fieldManagers(deployment, 'spec.replicas')).toEqual(['kubectl-edit']);
  });
});
