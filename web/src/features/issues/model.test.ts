import { describe, expect, it } from "vitest";
import type { Issue } from "@/lib/types";
import { issueBody, issueValues } from "./model";

const issue: Issue = {
  id: 1, vehicle_id: 2, vehicle_name: "Car", title: "Rattle", notes: null, priority: "low", noticed_on: "2026-03-01", odometer: 12000,
  fixed_on: "2026-04-01", service_record_id: 7, service_name: "Alignment", service_date: "2026-04-01", files: 0,
  created_by: 1, logged_by: "", can_edit: true,
};

describe("issueBody", () => {
  it("sends back what it was given", () => {
    expect(issueBody(issueValues(issue))).toEqual({ errors: {}, body: {
      title: "Rattle", notes: null, priority: "low", noticed_on: "2026-03-01", odometer: 12000, fixed_on: "2026-04-01", service_record_id: 7 } });
  });
  it("drops the service when the issue is open again", () => {
    expect(issueBody({ ...issueValues(issue), fixed_on: "" }).body).toMatchObject({ fixed_on: null, service_record_id: null });
  });
  it("reads a typed odometer with separators and refuses text", () => {
    expect(issueBody({ ...issueValues(issue), odometer: "12,345" }).body.odometer).toBe(12345);
    expect(issueBody({ ...issueValues(issue), odometer: "a lot" }).errors.odometer).toBeTruthy();
  });
  it("names what is missing", () => {
    expect(Object.keys(issueBody({ ...issueValues(issue), title: " ", noticed_on: "" }).errors).sort()).toEqual(["noticed_on", "title"]);
    expect(issueBody({ ...issueValues(issue), fixed_on: "2026-02-01" }).errors.fixed_on).toBeTruthy();
  });
});
