// The part behind {{$dynamic}} variables: the faker library, English only. Bruno's own table of generators
// is in the bruno part and reaches faker through globalThis.__faker.
import { faker } from 'faker-en';
globalThis.__faker = faker;
