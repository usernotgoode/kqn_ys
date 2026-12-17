import path from 'node:path';
import { runUiCopyCheck } from '@ihmeng/touch-ui/scripts/check-ui-copy.mjs';

runUiCopyCheck(path.resolve(import.meta.dirname, '..'), [
  '../../internal/dual',
]);
