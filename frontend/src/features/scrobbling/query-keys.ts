import { viewerQueryKey } from "../auth";

export const scrobblingKeys = {
  status: (generation: number) => viewerQueryKey(generation, "scrobbling", "status"),
  lastfmKey: (generation: number) => viewerQueryKey(generation, "scrobbling", "lastfm-key"),
};
