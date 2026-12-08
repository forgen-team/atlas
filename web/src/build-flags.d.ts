/**
 * Build flags (vite `define`): the public build (`npm run build`) has both false and drops the
 * Witems link and the punisher export screens; `build:internal` and `build:witems` have both true.
 */
declare const __WITEMS__: boolean;
declare const __PUNISHER__: boolean;
