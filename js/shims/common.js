// Only the parts of @usebruno/common the script classes use, taken from its source so that the rest of
// the package (and the faker library it bundles) is not loaded.
import interpolate from 'bruno-common/interpolate/index.ts';
import * as form from 'bruno-common/utils/form-data.ts';
import { mockDataFunctions } from 'bruno-common/utils/faker-functions.ts';
export { interpolate, mockDataFunctions };
export const utils = { getMediaType: form.getMediaType };
