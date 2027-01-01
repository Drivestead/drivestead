import { describe, expect, it } from "vitest";
import { barPercent, comparison, monthLabel, priceGap, spendParts } from "./insightsFormat";

const units = { distance: "mi", volume: "gal_us", economy: "mpg_us", currency: "USD" };
const metric = { key: "distance", label: "Distance", group: "Driving", kind: "distance" as const, help: "" };

describe("insights figures", () => {
  it("words a comparison", () => {
    const s = (v: number, p: number | null) => ({ vehicle_id: null, name: "", values: { distance: v }, previous: { distance: p } });
    expect(comparison(metric, s(110, 100), units)).toBe("▲ up 10% from 100 mi");
    expect(comparison(metric, s(90, 100), units)).toBe("▼ down 10% from 100 mi");
    expect(comparison(metric, s(100, 100), units)).toBe("No change from 100 mi");
    expect(comparison(metric, s(100, null), units)).toBe("No earlier figure");
  });
  it("orders spending and drops what had none", () => {
    const rows = spendParts({ vehicle_id: null, name: "", values: { fuel_spend: 5, service_spend: 9, maintenance_spend: 2, repair_spend: 7, upgrade_spend: 0 } });
    expect(rows.map((r) => r.label)).toEqual(["Repairs", "Fuel", "Maintenance"]);
  });
  it("sizes bars and words price gaps", () => {
    expect(barPercent(1, 1000)).toBe(2);
    expect(barPercent(0, 10)).toBe(0);
    expect(priceGap(-0.09, "USD")).toBe("9¢ cheaper");
    expect(priceGap(0.001, "USD")).toBe("About the same");
    expect(monthLabel("2026-03")).toBe("Mar 2026");
  });
});
