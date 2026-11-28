import { Barcode, CircleHelp, Hash, Layers, Timer, Type } from "lucide-react";
import type { ConflictCategory } from "../api/decoders";

/** 冲突类别的图标：列表行的标记、类别筛选与详情的原因标签共用。 */
export function ConflictCategoryIcon({ category, size = 14 }: { category: ConflictCategory; size?: number }) {
  switch (category) {
    case "structure":
      return <Hash size={size} aria-hidden="true" />;
    case "duration":
      return <Timer size={size} aria-hidden="true" />;
    case "text":
      return <Type size={size} aria-hidden="true" />;
    case "identifier":
      return <Barcode size={size} aria-hidden="true" />;
    case "grouping":
      return <Layers size={size} aria-hidden="true" />;
    case "other":
      return <CircleHelp size={size} aria-hidden="true" />;
  }
}
