import { viewerQueryKey } from "../auth";

export const subsonicKeys = {
  connection: (generation: number) => viewerQueryKey(generation, "subsonic", "connection"),
  apiKeys: (generation: number) => viewerQueryKey(generation, "subsonic", "api-keys"),
  settings: (generation: number) => viewerQueryKey(generation, "subsonic", "settings"),
};
