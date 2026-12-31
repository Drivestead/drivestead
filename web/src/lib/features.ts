import { useMe } from "@/features/auth/auth";

/**
 * Parts of the app an admin can hide for everyone, under Admin, Features.
 * Hiding only leaves them out of the menus, tabs and Home: links still open
 * them and the server treats them as before, except that
 * the line about replacing tires leaves the schedule and its alerts stop. Keep the names in step with
 * internal/app/features.go.
 */
export type Feature = "insights" | "reports" | "upgrades" | "expenses" | "warranties" | "documents" | "photos" | "tires" | "issues" | "timeline";

export const FEATURES: { name: Feature; label: string; where: string }[] = [
  { name: "insights", label: "Insights", where: "The page with the year in review and fuel prices." },
  { name: "reports", label: "Reports", where: "The page to set up reports. Scheduled ones are still emailed." },
  { name: "upgrades", label: "Upgrades", where: "The tab on each vehicle." },
  { name: "expenses", label: "Expenses", where: "The tab on each vehicle, and the expense categories in Settings. Repeating expenses are still added." },
  { name: "warranties", label: "Warranties", where: "The tabs on each vehicle and on Service, and the buttons on service records and upgrades." },
  { name: "documents", label: "Documents", where: "The tab on each vehicle, and Documents expiring on Home. Expiry alerts are still sent." },
  { name: "photos", label: "Photos", where: "The tab on each vehicle. The cover photo stays." },
  { name: "issues", label: "Issues", where: "The tab on each vehicle, the box on its overview, high priority issues on Home, and the list when you log a service." },
  { name: "timeline", label: "Timeline", where: "The tab on Insights and the link on each vehicle. While Insights is hidden, the timeline has a place in the menu instead." },
  { name: "tires", label: "Tires", where: "The tab on each vehicle, the box on its overview, and the line about replacing tires in the schedule with its alerts. Tire rotations stay." },
];

/** Tells whether a feature belongs on the screen. Anything not known to be hidden is shown. */
export function useShown(): (name: string) => boolean {
  const hidden = useMe().data?.hidden_features ?? [];
  return (name) => !hidden.includes(name as Feature);
}
