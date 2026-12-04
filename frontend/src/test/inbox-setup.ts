import { artistDataOf } from "./artist-data";
import { installArtistsApi, installFakeApi, installFakeSession, installOverviewApi } from "./fake-api";
import { installCatalogApi } from "./fake-catalog";
import { installCurationApi } from "./fake-curation";
import { installGovernanceApi } from "./fake-governance";
import { installInboxApi } from "./fake-inbox";
import { seedMatches } from "./matches-data";

export function setupInbox({ member = false, seed = true } = {}) {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: member ? "listener" : "curator" });
  installOverviewApi(api);
  const catalog = installCatalogApi(api, { groups: [] });
  const governance = installGovernanceApi(api, catalog);
  const curation = installCurationApi(api, governance);
  const artists = installArtistsApi(api, artistDataOf(), session);
  installInboxApi(api, governance, curation, artists, session);
  const matches = seed ? seedMatches(curation, catalog) : null;
  return { api, catalog, governance, curation, artists, matches };
}

export const inboxItemPath = (key: string, params: Record<string, string> = {}) =>
  `/inbox?${new URLSearchParams({ ...params, item: key })}`;
