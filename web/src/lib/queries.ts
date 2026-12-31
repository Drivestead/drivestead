import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { get } from "./api";
import type { Tires } from "@/features/tires/model";
import type {
  Attachment, Dashboard, ExpenseCategory, ExpenseList, FuelDefaults, FuelList, Issue, Reminder, ServiceRecord, ServiceType, Upgrade, Vehicle, VehicleDocument, Warranty,
} from "./types";

export const useVehicles = () => useQuery({ queryKey: ["vehicles"], queryFn: () => get<Vehicle[]>("api/vehicles") });
export const useVehicle = (id: number) =>
  useQuery({ queryKey: ["vehicles", id], queryFn: () => get<Vehicle>(`api/vehicles/${id}`) });
export const useFuel = (id: number) =>
  useQuery({ queryKey: ["fuel", id], queryFn: () => get<FuelList>(`api/vehicles/${id}/fuel`) });
export const useFuelDefaults = () =>
  useQuery({ queryKey: ["fuel-defaults"], queryFn: () => get<FuelDefaults>("api/fuel/defaults"), staleTime: 0 });
/** Service types: the caller's own, or with a vehicle ID that vehicle owner's (shared vehicles use the owner's list). */
export const useServiceTypes = (vehicleId?: number) =>
  useQuery({
    queryKey: ["service-types", vehicleId ?? "mine"],
    queryFn: () => get<ServiceType[]>(vehicleId ? `api/service-types?vehicle_id=${vehicleId}` : "api/service-types"),
  });
export const useService = (id: number) =>
  useQuery({ queryKey: ["service", id], queryFn: () => get<ServiceRecord[]>(`api/vehicles/${id}/service`), enabled: id > 0 });
export const useUpgrades = (id: number) =>
  useQuery({ queryKey: ["upgrades", id], queryFn: () => get<{ upgrades: Upgrade[]; categories: string[] }>(`api/vehicles/${id}/upgrades`), enabled: id > 0 });
export const useExpenses = (id: number) =>
  useQuery({ queryKey: ["expenses", id], queryFn: () => get<ExpenseList>(`api/vehicles/${id}/expenses`) });
export const useExpenseCategories = () =>
  useQuery({ queryKey: ["expense-categories"], queryFn: () => get<ExpenseCategory[]>("api/expense-categories") });
export const useReminders = (vehicleId?: number) =>
  useQuery({
    queryKey: ["reminders", vehicleId ?? "all"],
    // The line about the tires is worked out by the server and is not a
    // reminder, so it comes from a list of its own.
    queryFn: async () => {
      const [reminders, tires] = await Promise.all([
        get<Reminder[]>(vehicleId ? `api/vehicles/${vehicleId}/reminders` : "api/reminders"),
        get<Reminder[]>(`api/tires/schedule${vehicleId ? `?vehicle_id=${vehicleId}` : ""}`),
      ]);
      return [...reminders, ...tires];
    },
  });
export const useTires = (vehicleId: number) =>
  useQuery({ queryKey: ["tires", vehicleId], queryFn: () => get<Tires>(`api/vehicles/${vehicleId}/tires`) });
/** Every issue the caller can see, or those of one vehicle. */
export const useIssues = (vehicleId?: number) =>
  useQuery({
    queryKey: ["issues", vehicleId ?? "all"],
    queryFn: () => get<Issue[]>(vehicleId ? `api/vehicles/${vehicleId}/issues` : "api/issues"),
  });
export const useAttachments = (vehicleId: number, filter?: { service_record_id?: number; upgrade_id?: number; expense_id?: number; fuel_log_id?: number; issue_id?: number }) => {
  const qs = filter?.service_record_id ? `?service_record_id=${filter.service_record_id}`
    : filter?.upgrade_id ? `?upgrade_id=${filter.upgrade_id}`
    : filter?.expense_id ? `?expense_id=${filter.expense_id}`
    : filter?.issue_id ? `?issue_id=${filter.issue_id}`
    : filter?.fuel_log_id ? `?fuel_log_id=${filter.fuel_log_id}` : "";
  return useQuery({
    queryKey: ["attachments", vehicleId, qs],
    queryFn: () => get<Attachment[]>(`api/vehicles/${vehicleId}/attachments${qs}`),
  });
};
export const useWarranties = (vehicleId?: number) =>
  useQuery({
    queryKey: ["warranties", vehicleId ?? "all"],
    queryFn: () => get<Warranty[]>(vehicleId ? `api/vehicles/${vehicleId}/warranties` : "api/warranties"),
  });
export const useVehicleDocuments = (vehicleId: number) =>
  useQuery({ queryKey: ["documents", vehicleId], queryFn: () => get<VehicleDocument[]>(`api/vehicles/${vehicleId}/documents`) });
export const useDocuments = () =>
  useQuery({ queryKey: ["documents", "all"], queryFn: () => get<VehicleDocument[]>("api/documents") });
export const useDashboard = (vehicleId?: number) =>
  useQuery({
    queryKey: ["dashboard", vehicleId ?? "all"],
    queryFn: () => get<Dashboard>(`api/dashboard${vehicleId ? `?vehicle_id=${vehicleId}` : ""}`),
    // Another vehicle: the figures on screen stay until the new ones are in.
    placeholderData: keepPreviousData,
  });

/** Query keys to refresh after data changes. */
export const dataKeys = ["vehicles", "fuel", "fuel-defaults", "service", "upgrades", "expenses", "reminders", "dashboard", "attachments", "documents", "warranties", "tires", "issues", "timeline"];
