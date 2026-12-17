/* Why a control about clusters is off, worded once. */

import { Permissions } from '../../api/context';

export const CREATE_REASON = 'Your role cannot create hosted clusters (cloister-admin)';

export const createReason = (p: Pick<Permissions, 'manageClusters'>): string | null => (p.manageClusters === false ? CREATE_REASON : null);
