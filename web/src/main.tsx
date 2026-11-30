import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRouter, RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { isEnrollmentRequired, isUnauthorized } from "./lib/api";
import { meQueryKey } from "./lib/auth";
import { initTheme } from "./lib/theme";
import { routeTree } from "./routeTree.gen";
import "./index.css";

// When any request finds the session gone (for example, it expired or an
// admin reset the password), forget the user and go to the login page. When
// an admin starts requiring two-factor while a user without it is signed in,
// send them to set it up.
function handleError(error: unknown) {
  const { pathname, href } = router.state.location;
  if (isEnrollmentRequired(error) && pathname !== "/two-factor-setup") {
    void queryClient
      .invalidateQueries({ queryKey: meQueryKey, refetchType: "all" })
      .finally(() => router.navigate({ to: "/two-factor-setup" }));
    return;
  }
  if (!isUnauthorized(error) || pathname === "/login" || pathname === "/setup") {
    return;
  }
  queryClient.setQueryData(meQueryKey, null);
  void router.navigate({ to: "/login", search: { redirect: href } });
}

const queryClient = new QueryClient({
  queryCache: new QueryCache({ onError: handleError }),
  mutationCache: new MutationCache({ onError: handleError }),
  defaultOptions: {
    queries: {
      // A 401, or a 403 that asks for two-factor setup, will not succeed on
      // retry.
      retry: (failureCount, error) =>
        !isUnauthorized(error) && !isEnrollmentRequired(error) && failureCount < 3,
    },
  },
});

const router = createRouter({
  routeTree,
  context: { queryClient },
  defaultPreload: "intent",
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

initTheme();

const root = document.getElementById("root");
if (!root) {
  throw new Error("Missing #root element");
}

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
