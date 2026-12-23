// A simplified, self-drawn outline of Switzerland (longitude, latitude),
// projected into a 1000 × 640 box. It is a silhouette for the hero and the
// coverage map, not a survey: no third-party map data, no tiles.
export const VIEW_W = 1000;
export const VIEW_H = 640;

const OUTLINE: readonly (readonly [number, number])[] = [
  [5.96, 46.13], [6.12, 46.14], [6.3, 46.25], [6.24, 46.31], [6.47, 46.42], [6.78, 46.4], [6.84, 46.13],
  [7.04, 45.93], [7.33, 45.91], [7.55, 45.99], [7.87, 45.92], [8.09, 46.27], [8.4, 46.45], [8.46, 46.24],
  [8.65, 46.12], [8.78, 45.99], [8.95, 45.83], [9.04, 45.84], [9.07, 46.08], [9.25, 46.23], [9.29, 46.5],
  [9.46, 46.38], [9.56, 46.3], [9.95, 46.38], [10.13, 46.23], [10.05, 46.54], [10.45, 46.54], [10.49, 46.86],
  [10.13, 46.85], [9.87, 47.01], [9.6, 47.06], [9.53, 47.27], [9.67, 47.39], [9.56, 47.54], [9.18, 47.66],
  [8.87, 47.7], [8.73, 47.79], [8.56, 47.81], [8.4, 47.65], [8.2, 47.62], [7.7, 47.54], [7.59, 47.59],
  [7.5, 47.46], [7.18, 47.49], [6.98, 47.49], [6.94, 47.29], [6.7, 47.04], [6.43, 46.76], [6.13, 46.56],
  [6.07, 46.41],
];

/** Longitude and latitude to the box; latitude is stretched by 1/cos(46.8°). */
export function project(lon: number, lat: number): [number, number] {
  return [((lon - 5.85) / 4.75) * VIEW_W, (47.88 - lat) * 300 + 10];
}

export const POLYGON: readonly (readonly [number, number])[] = OUTLINE.map(([lon, lat]) => project(lon, lat));

/** The outline as an SVG path. */
export const OUTLINE_PATH = `M${POLYGON.map(([x, y]) => `${x.toFixed(1)} ${y.toFixed(1)}`).join("L")}Z`;

export type RegionCode = "ZH" | "BE" | "GE" | "TI";

export interface Region {
  code: RegionCode;
  name: string;
  x: number;
  y: number;
}

/** The four service regions and the hub each one is drawn around. */
export const REGIONS: readonly Region[] = (
  [
    ["ZH", "Zürich", 8.54, 47.37],
    ["BE", "Bern", 7.45, 46.95],
    ["GE", "Genève", 6.14, 46.2],
    ["TI", "Ticino", 8.95, 46.0],
  ] as const
).map(([code, name, lon, lat]) => {
  const [x, y] = project(lon, lat);
  return { code, name, x, y };
});

/** Ray casting: whether a point of the box lies inside the outline. */
export function inside(x: number, y: number): boolean {
  let hit = false;
  for (let i = 0, j = POLYGON.length - 1; i < POLYGON.length; j = i++) {
    const [xi, yi] = POLYGON[i] as readonly [number, number];
    const [xj, yj] = POLYGON[j] as readonly [number, number];
    if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) hit = !hit;
  }
  return hit;
}

/** The region whose hub is nearest. */
export function nearestRegion(x: number, y: number): RegionCode {
  let best = REGIONS[0] as Region;
  let dist = Infinity;
  for (const r of REGIONS) {
    const d = (r.x - x) ** 2 + (r.y - y) ** 2;
    if (d < dist) [best, dist] = [r, d];
  }
  return best.code;
}

/** The service region of a postcode; the same rule as crm-service. */
export function regionForPostal(plz: string): RegionCode {
  if (!/^\d{4}$/.test(plz)) return "ZH";
  if (plz[0] === "6" && plz[1] !== undefined && plz[1] >= "5") return "TI";
  if (plz[0] === "1") return "GE";
  if (plz[0] === "2" || plz[0] === "3" || plz[0] === "4") return "BE";
  return "ZH";
}
