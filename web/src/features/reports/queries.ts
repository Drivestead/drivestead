import { useQuery } from "@tanstack/react-query";
import { get } from "@/lib/api";
import type { Report, ReportRun, ReportsResponse } from "@/lib/types";

export const useReports = () => useQuery({ queryKey: ["reports"], queryFn: () => get<ReportsResponse>("api/reports") });

export const useReport = (id: number | undefined) =>
  useQuery({ queryKey: ["reports", id], queryFn: () => get<Report>(`api/reports/${id}`), enabled: !!id });

export const useReportRuns = (id: number | undefined) =>
  useQuery({ queryKey: ["reports", id, "runs"], queryFn: () => get<ReportRun[]>(`api/reports/${id}/runs`), enabled: !!id });

export const useReportRun = (runId: number | null) =>
  useQuery({ queryKey: ["report-run", runId], queryFn: () => get<ReportRun>(`api/report-runs/${runId}`), enabled: runId != null });
