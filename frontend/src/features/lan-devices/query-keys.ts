import { viewerQueryKey } from "../auth";

export const lanDeviceKeys = {
  settings: (generation: number) => viewerQueryKey(generation, "lan-devices", "settings"),
  devices: (generation: number) => viewerQueryKey(generation, "lan-devices", "devices"),
};
