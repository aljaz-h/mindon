import { useQuery } from "@tanstack/react-query";
import { ApiError, api, setCsrf } from "../lib/api";
import { keys } from "../lib/queries";
import type { Me } from "../lib/types";

/** The signed-in user, or null when signed out. */
export function useMe() {
  return useQuery({
    queryKey: keys.me,
    queryFn: async () => {
      try {
        const me = await api<Me>("/api/auth/me");
        setCsrf(me.csrf);
        return me;
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null;
        throw e;
      }
    },
    staleTime: Infinity,
  });
}

export function useSetupStatus() {
  return useQuery({
    queryKey: keys.setup,
    queryFn: () => api<{ needsSetup: boolean; demo: boolean }>("/api/setup"),
    staleTime: Infinity,
  });
}

export function canManage(me: Me | null | undefined) {
  return me?.user.role === "admin";
}

/** Editors can change monitoring settings; only admins act on containers. */
export function canEdit(me: Me | null | undefined) {
  return me?.user.role === "admin" || me?.user.role === "editor";
}
