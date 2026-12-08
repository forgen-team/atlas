import type { Config } from "tailwindcss";
import { compat as preset } from "@wooo-jin/tailwind-preset";

// Colors, type scale and spacing come from @wooo-jin/tailwind-preset (compat while screens move to the strict scale).
const config: Config = {
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  presets: [preset],
  plugins: [],
};

export default config;
