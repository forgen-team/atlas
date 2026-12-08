/**
 * All area dictionaries. Area = a folder of web/src (app · common = shared · witems · pages/<folder>).
 * Every area is registered here up front — work on one folder edits only its own dict/<area>.ts, never this file.
 */
import { app } from "./app";
import { ask } from "./ask";
import { code } from "./code";
import { common } from "./common";
import { features } from "./features";
import { knowledge } from "./knowledge";
import { map } from "./map";
import { ops } from "./ops";
import { settings } from "./settings";
import { today } from "./today";
import { witems } from "./witems";

/** Area name → dictionary. Every key starts with "<area>." (__tests__/dict.test.ts). */
export const areas = { app, ask, code, common, features, knowledge, map, ops, settings, today, witems };

export const dictionaries = {
  en: { ...app.en, ...ask.en, ...code.en, ...common.en, ...features.en, ...knowledge.en, ...map.en, ...ops.en, ...settings.en, ...today.en, ...witems.en },
  ko: { ...app.ko, ...ask.ko, ...code.ko, ...common.ko, ...features.ko, ...knowledge.ko, ...map.ko, ...ops.ko, ...settings.ko, ...today.ko, ...witems.ko },
};

export type MessageKey = keyof typeof dictionaries.en;
