import type { ArtistData } from "./artist-data";
import type { CurationData } from "./curation-data";
import type { FakeApi, FakeSession } from "./fake-api";
import type { GovernanceData } from "./governance-data";
import { jsonResponse, sampleResponse } from "./http";
import { respondToInbox } from "./inbox-data";

export function installInboxApi(api: FakeApi, governance: GovernanceData, curation: CurationData, artists: ArtistData | null = null, session?: FakeSession) {
  api.on("GET", "/api/v1/admin/inbox", ({ path }) => {
    if (session !== undefined) {
      const account = session.current === null ? undefined : session.accounts[session.current];
      if (account === undefined) return sampleResponse("errors/unauthorized");
      if (account.role !== "admin") return sampleResponse("errors/forbidden");
    }
    const result = respondToInbox(governance, curation, artists, new URL(path, "http://localhost").searchParams);
    return jsonResponse(result.status, result.body);
  });
}
