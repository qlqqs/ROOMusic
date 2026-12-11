import { viewerQueryKey } from "../auth";

export const backgroundKeys = {
  queues: (generation: number) => viewerQueryKey(generation, "background", "queues"),
};
