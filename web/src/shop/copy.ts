// German marketing copy per catalog code. Prices never live here: they come
// from the live catalog, so a change in Catalog Studio reaches the site.
export const CLAIMS: Record<string, string> = {
  mobile_start: "Unbegrenzt telefonieren und SMS in der Schweiz, 10 GB mit 4G.",
  mobile_plus_5g: "Unbegrenzt telefonieren, SMS und 5G-Daten in der ganzen Schweiz.",
  mobile_europe_5g: "Unbegrenzt in der Schweiz, dazu 40 GB und 1000 Minuten in EU und UK.",
  mobile_world_pro: "Unbegrenzt in der Schweiz und Europa, 15 GB in 60 weiteren Ländern.",
  addon_roaming_europe: "10 GB und 300 Minuten pro Monat in EU und UK.",
  addon_multisim: "Zweite SIM oder eSIM auf derselben Nummer, für Uhr oder Tablet.",
  fiber_1g: "Glasfaser mit 1 Gbit/s im Up- und Download. FiberBox 6 inklusive.",
  fiber_10g: "Glasfaser mit 10 Gbit/s symmetrisch. FiberBox Pro Wi-Fi 7 inklusive.",
  home_5g: "Internet ohne Kabel über 5G, bis 1 Gbit/s. Ideal in den Alpentälern.",
  tv_basic: "200 Sender, 7 Tage Replay, TV-Box 4K HDR inklusive.",
  tv_plus_4k: "300 Sender, 60 davon in 4K, 7 Tage Replay und 500 Stunden Aufnahmen.",
  tv_cinema_sports: "Premium-Filme und Live-Sport.",
  tv_replay: "Replay auf 30 Tage verlängert.",
  tv_extra_box: "Eine zweite TV-Box 4K HDR für ein weiteres Zimmer.",
  landline: "Unbegrenzt telefonieren auf Schweizer Fest- und Mobilnetze.",
};

export const KIND_LABEL: Record<string, string> = {
  mobile: "Mobile",
  internet: "Internet",
  tv: "TV",
  landline: "Festnetz",
  addon: "Option",
};

export const STATE_LABEL: Record<string, string> = {
  operational: "In Betrieb",
  degraded: "Eingeschränkt",
  outage: "Störung",
};

export const SERVICE_LABEL: Record<string, string> = {
  mobile: "Mobile",
  internet: "Internet",
  tv: "TV",
  landline: "Festnetz",
  support: "Kundendienst",
};

export const claim = (code: string, fallback: string) => CLAIMS[code] ?? fallback;
