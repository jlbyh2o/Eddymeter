import { useQuery } from "@tanstack/react-query";
import { SearchIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { subnetLookupQueryOptions } from "@/lib/subnet-labels";

/**
 * A small form that shows which subnet label an address gets. The result
 * refreshes when labels change, because label changes invalidate every
 * query under the subnet-labels key.
 */
export function SubnetLookup() {
  const [address, setAddress] = useState("");
  const [submitted, setSubmitted] = useState<string | null>(null);
  const lookup = useQuery({
    ...subnetLookupQueryOptions(submitted ?? ""),
    enabled: submitted !== null,
    retry: false,
  });
  const result = submitted !== null ? lookup.data : undefined;
  const [winner, ...others] = result?.matches ?? [];

  return (
    <Card size="sm" className="shadow-2xs">
      <CardContent className="grid gap-3">
        <form
          className="grid gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            const trimmed = address.trim();
            setSubmitted(trimmed === "" ? null : trimmed);
          }}
        >
          <Label htmlFor="lookup-address">Test an address</Label>
          <div className="flex flex-wrap gap-2">
            <Input
              id="lookup-address"
              name="lookup-address"
              className="max-w-xs font-mono"
              autoComplete="off"
              spellCheck={false}
              autoCapitalize="none"
              placeholder="10.0.20.15"
              value={address}
              onChange={(event) => {
                setAddress(event.target.value);
                setSubmitted(null);
              }}
            />
            <Button type="submit" variant="outline" disabled={lookup.isFetching}>
              <SearchIcon data-icon="inline-start" />
              Look up
            </Button>
          </div>
        </form>
        <FormError message={submitted !== null ? errorText(lookup.error) : null} />
        {result && (
          <div className="text-sm" aria-live="polite">
            {winner ? (
              <p>
                <span className="font-mono">{result.address}</span> is labeled{" "}
                <span className="font-medium">{winner.name}</span>{" "}
                <span className="text-muted-foreground">
                  (via <span className="font-mono">{winner.cidr}</span>)
                </span>
              </p>
            ) : (
              <p>
                <span className="font-mono">{result.address}</span> has no label.
              </p>
            )}
            {others.length > 0 && (
              <p className="text-muted-foreground">
                Also within:{" "}
                {others.map((match, i) => (
                  <span key={match.cidr}>
                    {i > 0 && ", "}
                    {match.name} (<span className="font-mono">{match.cidr}</span>)
                  </span>
                ))}
              </p>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
