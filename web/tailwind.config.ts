import type { Config } from "tailwindcss";
import { compat as preset } from "@forgen-team/tailwind-preset";

// Colors, type scale and spacing come from @forgen-team/tailwind-preset (compat while screens move to the strict scale).
const config: Config = {
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  presets: [preset],
  plugins: [],
};

export default config;
