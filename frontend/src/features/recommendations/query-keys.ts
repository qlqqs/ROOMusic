import { viewerQueryKey } from "../auth";

export const recommendationKeys = {
  settings: (generation: number) => viewerQueryKey(generation, "recommendations", "settings"),
};
