/**
 * Reading numbers people type or paste. The one rule that matters: text that
 * can't be read is reported, never turned into nothing or zero.
 */

/**
 * How a lone comma or point before three digits is read, which is the only
 * case where the same text could be two numbers:
 *  - money: "1,200" is twelve hundred; "12,50" has a decimal comma.
 *  - decimal (price per unit, volume): "3,459" is a decimal comma, as pumps
 *    outside the US show it.
 *  - distance (trip meter): "1,250" is twelve hundred and fifty.
 *  - whole (odometer and counts): "16,300" and "16.300" are thousands.
 */
export type NumberKind = "money" | "decimal" | "distance" | "whole";

const commaGroups = /^-?[1-9]\d{0,2}(,\d{3})+(\.\d*)?$/;
const pointGroups = /^-?[1-9]\d{0,2}(\.\d{3})+(,\d*)?$/;
const spaceGroups = /^-?[1-9]\d{0,2}( \d{3})+([.,]\d*)?$/;
const point = /^-?(\d+(\.\d*)?|\.\d+)$/;
const comma = /^-?(\d+,\d*|,\d+)$/;

function read(t: string, kind: NumberKind): number | undefined {
  if (spaceGroups.test(t)) return Number(t.replace(/ /g, "").replace(",", "."));
  if (kind === "whole" && pointGroups.test(t) && !t.includes(",")) return Number(t.replace(/\./g, ""));
  if (point.test(t)) return Number(t);
  if (comma.test(t)) {
    const places = t.length - t.indexOf(",") - 1;
    if (kind === "decimal") return Number(t.replace(",", "."));
    if (commaGroups.test(t)) return Number(t.replace(/,/g, ""));
    return places <= 2 ? Number(t.replace(",", ".")) : undefined;
  }
  if (commaGroups.test(t)) return Number(t.replace(/,/g, ""));
  // "1.234,56", or "1.234.567"
  if (pointGroups.test(t)) return Number(t.replace(/\./g, "").replace(",", "."));
  return undefined;
}

/** The number; null for an empty field; undefined for text that isn't a number. */
export function parseNumber(s: string | undefined | null, kind: NumberKind): number | null | undefined {
  const t = String(s ?? "").trim().replace(/[\u00a0\u202f]/g, " ");
  if (t === "") return null;
  const n = read(t, kind);
  if (n === undefined || !Number.isFinite(n)) return undefined;
  return kind === "whole" ? Math.round(n) : n;
}

export const UNREADABLE = "Enter a number, such as 1,234.56";
export const UNREADABLE_WHOLE = "Enter a whole number, such as 16300";

export type Errors = Record<string, string>;

/**
 * Reads the numbers of one form. Each unreadable field is noted in errors
 * under its name; the form must not be sent while there are any.
 */
export function numberReader(errors: Errors = {}) {
  const get = (name: string, s: string | undefined | null, kind: NumberKind): number | null => {
    const n = parseNumber(s, kind);
    if (n === undefined) errors[name] = kind === "whole" ? UNREADABLE_WHOLE : UNREADABLE;
    return n ?? null;
  };
  const cents = (name: string, s: string | undefined | null) => {
    const n = get(name, s, "money");
    return n === null ? null : Math.round(n * 100);
  };
  return { errors, get, cents };
}
