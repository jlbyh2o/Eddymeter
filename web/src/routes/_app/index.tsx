import { createFileRoute, redirect } from "@tanstack/react-router";

// The Explore page is the landing page after signing in.
export const Route = createFileRoute("/_app/")({
  beforeLoad: () => {
    throw redirect({ to: "/explore", replace: true });
  },
});
