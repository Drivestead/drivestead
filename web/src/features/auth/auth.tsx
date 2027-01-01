import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, get, resumeSession, setCsrfToken } from "@/lib/api";
import { ensureOwner, wipeOfflineDocs } from "@/lib/offlineDocs";
import { applyAccent } from "@/components/layout/theme";
import type { AuthConfig, Me } from "@/lib/types";

export function useAuthConfig() {
  return useQuery({ queryKey: ["auth-config"], queryFn: () => get<AuthConfig>("api/auth/config"), staleTime: 60_000 });
}

async function fetchMe(): Promise<Me> {
  const me = await get<Me>("api/auth/me");
  setCsrfToken(me.csrf_token);
  // Documents saved offline by another account never show to this one.
  await ensureOwner(me.user.id);
  return me;
}

/**
 * The signed-in user, or null. Also primes the CSRF token. If the session
 * has lapsed on a remembered device, a new one is started silently.
 */
export function useMe() {
  return useQuery({
    queryKey: ["me"],
    queryFn: async () => {
      try {
        return await fetchMe();
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 401)) throw e;
      }
      // No answer from the resume (offline, server error) throws here and
      // leaves the offline documents alone.
      if (await resumeSession()) {
        try {
          return await fetchMe();
        } catch (e) {
          if (!(e instanceof ApiError && e.status === 401)) throw e;
        }
      }
      // The server says there's no valid session: drop offline copies.
      await wipeOfflineDocs();
      return null;
    },
    staleTime: 5 * 60_000,
  });
}

export function useUser() {
  const { data } = useMe();
  if (!data) throw new Error("useUser outside an authenticated route");
  return data.user;
}

/** Shows the signed-in user's highlight color, and the plain one once nobody is signed in. */
export function useAccent() {
  const { data } = useMe();
  // undefined: not known yet, so the color from last time stays.
  const accent = data === undefined ? undefined : (data?.user.accent ?? null);
  React.useEffect(() => { if (accent !== undefined) applyAccent(accent); }, [accent]);
}

/** Sends the user to login when any API call reports an expired session. */
export function useUnauthorizedListener() {
  const qc = useQueryClient();
  React.useEffect(() => {
    const h = () => {
      void wipeOfflineDocs();
      qc.setQueryData(["me"], null);
    };
    window.addEventListener("vet:unauthorized", h);
    return () => window.removeEventListener("vet:unauthorized", h);
  }, [qc]);
}
