import { useEffect, useState } from "react";

/** 变为 true 后持续 ms 毫秒才返回 true，变回 false 立即返回 false：短暂的抖动不显示出来。 */
export function useDelayedFlag(flag: boolean, ms: number): boolean {
  const [elapsed, setElapsed] = useState(false);
  useEffect(() => {
    if (!flag) return;
    const timer = window.setTimeout(() => setElapsed(true), ms);
    return () => {
      window.clearTimeout(timer);
      setElapsed(false);
    };
  }, [flag, ms]);
  return flag && elapsed;
}
