// The time zones of the IANA database by region, for a select.

/** A time zone with the name of its city. */
export interface NamedTimezone {
    zone: string;
    city: string;
}

/** The time zones of a region; region is null for the zones without one, such as UTC. */
export interface TimezoneGroup {
    region: string | null;
    zones: NamedTimezone[];
}

/**
 * Groups zones by the first part of their names, in the order in which the
 * regions appear, with the zones without a region first. The city is the
 * rest of the name with spaces: "America/Argentina/Buenos_Aires" is
 * "Argentina/Buenos Aires" of America.
 */
export function groupTimezones(zones: readonly string[]): TimezoneGroup[] {
    const groups = new Map<string | null, NamedTimezone[]>([[null, []]]);
    for (const zone of zones) {
        const slash = zone.indexOf('/');
        const region = slash < 0 ? null : zone.slice(0, slash);
        const list = groups.get(region) ?? [];
        list.push({ zone, city: zone.slice(slash + 1).replaceAll('_', ' ') });
        groups.set(region, list);
    }
    return [...groups].flatMap(([region, list]) => (list.length === 0 ? [] : [{ region, zones: list }]));
}
