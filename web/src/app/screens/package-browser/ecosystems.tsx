import {
  EcosystemTile,
  type EcosystemTileProps,
} from "@/components/ecosystem-tile";

import { baseEcosystem, SERVER_TO_TILE } from "./ecosystem-map";

type TileSize = NonNullable<EcosystemTileProps["size"]>;

/** The real ecosystem glyph for a server ecosystem id (generic package glyph when unknown). */
export function EcosystemGlyphTile({
  ecosystem,
  size = "sm",
}: {
  ecosystem: string;
  size?: TileSize;
}) {
  const tile = SERVER_TO_TILE[baseEcosystem(ecosystem)];
  return tile ? (
    <EcosystemTile ecosystem={tile} variant="glyph" size={size} />
  ) : (
    <EcosystemTile
      ecosystem="unknown"
      name={ecosystem}
      variant="glyph"
      size={size}
    />
  );
}
