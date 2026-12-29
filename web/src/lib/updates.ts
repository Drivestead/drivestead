import { useQuery } from "@tanstack/react-query";
import { get } from "./api";

export type Updates = {
  check: boolean;
  banner: boolean;
  current: string;
  /** False for a build that isn't a release, which can't be compared. */
  release_build: boolean;
  latest: string;
  available: boolean;
  url: string;
  dismissed: boolean;
  checked_at: number;
  error: string;
};

export const useUpdates = () =>
  useQuery({ queryKey: ["admin", "updates"], queryFn: () => get<Updates>("api/admin/updates"), staleTime: 60 * 60 * 1000, retry: false });
