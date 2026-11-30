import { useQuery } from "@tanstack/react-query";
import { InternetRequiredNotice } from "@/components/internet-required-notice";
import { fetchReferenceData, geoDataOffline } from "@/lib/api";
import { referenceDataQueryKey } from "@/lib/settings";

/**
 * Shows a notice when AS and country lookups are unavailable because the
 * server cannot download their data.
 */
export function ReferenceDataNotice() {
  const referenceData = useQuery({
    queryKey: referenceDataQueryKey,
    queryFn: ({ signal }) => fetchReferenceData(signal),
    refetchInterval: 5 * 60_000,
  });

  if (!referenceData.isSuccess || !geoDataOffline(referenceData.data)) {
    return null;
  }
  return (
    <InternetRequiredNotice>
      AS numbers and countries are shown once Flowalyzer can download its IP database.
    </InternetRequiredNotice>
  );
}
