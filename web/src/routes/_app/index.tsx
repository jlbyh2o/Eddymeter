import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchHealth } from "@/lib/api";

export const Route = createFileRoute("/_app/")({
  component: HomePage,
});

function HomePage() {
  const health = useQuery({
    queryKey: ["health"],
    queryFn: ({ signal }) => fetchHealth(signal),
    refetchInterval: 30_000,
  });

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Welcome to Flowalyzer</h1>
        <p className="text-muted-foreground">
          Flow collection and reporting are under construction.
        </p>
      </div>
      <ReferenceDataNotice />
      <Card className="max-w-md">
        <CardHeader>
          <CardTitle>Service status</CardTitle>
          <CardDescription>Live status of the Flowalyzer API.</CardDescription>
        </CardHeader>
        <CardContent className="flex items-center gap-3">
          {health.isPending && <Badge variant="secondary">Checking…</Badge>}
          {health.isError && <Badge variant="destructive">Unreachable</Badge>}
          {health.isSuccess && (
            <>
              <Badge>Online</Badge>
              <span className="text-sm text-muted-foreground">Version {health.data.version}</span>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
