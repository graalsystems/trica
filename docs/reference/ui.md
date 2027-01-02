# Web UI

A single-page application in `web/` (React 19, TypeScript strict, Vite, react-router 7, TanStack
Query 5), served by `internal/web`. Structural choices: ADR 0018, ADR 0019, ADR 0024 and ADR 0040 (the look). This page is what a user, a
developer and an operator need; when it and the code disagree, the code wins.

## What it shows

| Address | Screen |
|---|---|
| `/` | The physical estate at a glance: one tile per device (kind icon, health, power draw, inlet and outlet temperatures, critical log events), grouped by rack (top of the rack first) or by kind, with counts per health and the total power; a large group folds its healthy devices. Then search examples and the other sections |
| `/search?q=<query>` | Results grouped by type, largest group first, with the count per type. A group that is only partly shown links to `/search?q=<query>&type=<type>` (the whole type, paged, `offset=`) |
| `/objects?q=&type=&site=&health=&presence=&sort=&offset=` | **All objects**, whatever their type, from the sidebar: name, type (the device `role` for a device), parent or site (what a component is part of, else the site; for a disk in a controller, the server then the controller, `srv-01 › Slot 0 · Smart Array P440ar Controller`; ADR 0065), health (for a type that reports one) and status, 50 a page. The filters build one `GET /objects` call: `type=`, `sort=` (name, type, last seen, first seen) and a TQL `q` of `site:<id>`, `health:<value>`, `status:absent` or `status:active,absent` (present objects only by default), and the reader's own text in parentheses, so that an `OR` in it stays inside the other filters. A query the server does not understand is said as such |
| `/objects/<id>` | A header with the object's kind (icon and word from `type` and the device `role`), health, status and key facts (vendor, model, serial, addresses, uptime, power, rack and U), then tabs kept in the address (`?tab=`): **Overview** (attributes grouped by what the schema says they are, units formatted; for an application, first **Instances by environment** (ADR 0069): its instances, grouped by the environment they are deployed in, with health, version and sync status; then **Dependencies** (ADR 0077, ADR 0011): a small graph of the application and its neighbours, what it **depends on** and what it is **needed by** (one row per application, saying whether the link moves impact or is evidence only, with its kinds of evidence and the relations behind it, their reasons and sources; evidence-only rows apart, under a note that a declaration in the catalogue is what makes one count), and **If this application fails**, the applications that go down or degrade), **Components** (what sits inside, `parent:"<id>"`, one table per type with its health, worst first), **Relations**, **History**, **Provenance**. Provenance is the table of **attributes with their provenance** (source, confidence, first and last seen; other sources' claims behind a disclosure; a value with no provenance says so), relations and dependencies seen from this object (names and inverse names from the schema; where a relation of a group carries attributes, such as the evidence, reasons and level of *relies on* or of a deduced cable, a **Details** column shows each one under its label from the schema, the reasons one per line), timeline of changes in words (older changes on demand). The overview tab ends with **Trends** (ADR 0045): one curve per measurement the type declares as a series and the object holds as a number now or read in the last 30 days (a withdrawn measurement keeps its curve, ending in a gap, with a *No current value* note; #167) (power, temperatures, fan speed, optical levels, an Internet access's latency, loss and uptime…), over 24 h, 7 days or 30 days (`?range=7d`, `30d`; 24 h by default): the average as a line, the lowest and highest readings as a band, a gap where there was no reading; the pointer or the arrow keys (Home, End, Escape) read one bucket out under the curve, and a sentence gives the last, lowest and highest values. After the trends, a device's firmware is a **Firmware** table (ADR 0046): each component with its location, version, release date and age (flagged past two years), and whether another device of the same model runs a newer release; the raw `name=version` lists are not repeated in the attribute cards. A device whose model has face images gets, under its header, **Front and rear** (ADR 0047): each face drawn from the library with its disks, power supplies, fans, ports and slots in their places, a spot coloured by the worst health of what it holds (else, for a port, link up or down) and dashed when nothing is reported there; hovering or focusing a spot gives its part's details beside the drawing, a click opens the part; the parts whose names do not say where they sit are listed under the drawing, not guessed. A face whose image has no layout (upstream photographs) is drawn without spots. Before it, a device the library knows gets **Device model** (ADR 0048): when the library is not sure which chassis it is, a callout "Variant not certain — choose the chassis" with the reason, the candidates' fronts side by side to choose from (see "Declaring the physical layout"), and a "Variant not certain" pill in the header; when it is sure, the model and the rule that decided it (part number, model name, rack-mount suffix, or "Declared by X") |
| `/discrepancies?status=&kind=&offset=` | Declared against observed; open by default. The kind is chosen from a translated list ([discrepancies.md](discrepancies.md)); a `location_conflict` lists the places that disagree (or, for racks in two sites, the racks), the site of each and who said so |
| `/applications?filter=&domain=&hosting=` | **Applications** (ADR 0077), in the sidebar under Inventory: every application the reader may read, with its domain, criticality and hosting, its owner, its instances (total and per environment), the worst health they report (in the deployment tool's words) and the number of links, in or out, that are declared and that have evidence (one link may be both). Filters, kept in the address: by domain, by hosting, **evidence without declaration** (`filter=undeclared`, what is left to review) and **declared without evidence** (`filter=unevidenced`, what nothing confirms); under either of the two, only the applications with such a link are listed, the counts cover those links, and a column names them. On a phone each row is a card. The **Map** tab (`?tab=map`) draws the same answer, loaded with the graph engine only when it is opened: one box per application (thicker border and the health written under the name when it is not good, cut corners for SaaS), one arrow per link, from the application to what it uses, solid with its kind for a declared link, dashed for evidence only. Evidence links are off until **Show evidence links** is ticked (on by itself under *evidence without declaration*); an application used by more than a third of the others, and by four at least, is a hub: listed beside the map with its number of users, not drawn until asked. A click on a box opens the application; the links drawn are also a table |
| `/proposals?status=&offset=` | Proposals waiting for a decision (pending by default); `/proposals/<id>` shows the preview of what it would change |
| `/health` | The equipment tiles grouped by kind, then the last run of each source, failing sources first; a source a collector module describes links to its instance page, and a link leads to `/collectors` |
| `/collectors` | **Collectors** (French: Collecteurs), in the sidebar after Health (ADR 0055): every collector module of the server (title, vendors, protocol, deployment, instances by status, what its fakes are built from), "Available, not configured" for one with no instance, and, apart, the sources no module claims. The host agent is the module `agent` |
| `/collectors/<kind>?status=&offset=` | One module: its summary (in the reader's language), read-only guarantee, the object types it collects (each leading to `/objects?type=`, and "Objects from this collector" to `source:<kind>:*`), its configuration (address form, username and secret use, the options table with type, default, allowed values and description; a `secret_reference` option is marked), what it was tested with and a link to its README, and its instances, failing first, filterable by status |
| `/collectors/<kind>/<name>` | One instance: status and origin; the configuration of its target (address, interval, timeout, routing domain, TLS with a warning when the certificate is not verified, options); the credential references when the API gives them (administrators only, otherwise a note says so); the last run (times, duration, items, failures, error, warnings); a link to the objects this source reports. A "reported" instance (remote collector, host agent) has only its health |
| `/rooms`, `/rooms/<id>` | Every room; the floor plan of one room (SVG, racks on a grid of the room's tiles, 600 mm unless the room sets `tile_mm`; north is up, the bar on a rack is its front) with a table of its racks. Racks stand in the room directly or through a row |
| `/topology?level=&id=&sel=&rot=` | The isometric map, one level at a time (all sites, a site, a room, a rack, the unplaced devices), with live traffic. See "Topology map" below |
| `/topology?view=network&site=&rack=&vlan=&classes=` | The layer-2 links: a layered graph (Cytoscape + ELK) of the devices that have a link, a legend, filters, and the same links as a table. See "Topology" below |
| `/racks/<id>` | Front and rear elevations of one rack (SVG, U 1 at the bottom) with free units, a table of what is mounted, and the devices mounted without a position. Opened from the floor plan, from a rack's object page, or from the room page |

Every address is a deep link: filters, the open type and the page are in the URL, and the
application answers any of them (the server returns the shell for client routes). The search field
reads its query from the address on `/search`.

The query is the language of `docs/reference/tql.md`: free text (exact first, typo-tolerant when
nothing matches) or `type:device vendor:arista os_version<4.20`.

### Racks and rooms: what the drawing relies on

From the schema as it is (`internal/schema/builtin.yaml`): the `mounted_in` relation carries
`position` (U of the lowest unit, 1 = bottom) and `face` (`front`, `rear`); the device's model
(`device_type`, through `instance_of`) carries `u_height` and `full_depth`; the rack carries
`u_height`, `floor_x`, `floor_y` (tiles east and south of the room's north-west corner) and
`facing`; the room carries `width_mm`, `depth_mm` and `tile_mm` (the side of a tile, 600 when not
set; ADR 0030).

- **Mounted from the rear** means the device's front faces the rear of the rack (the usual
  rack-elevation convention, and the airflow check's): the rear elevation shows its front (a switch's ports), the
  front elevation its rear.
- A **full-depth** device is drawn on its face and as a dashed shadow on the other; it blocks both.
  A **shallow** device is a dashed outline with its name on the other face: the unit reads as used
  from behind, stays free there (a shallow device may face it) and still takes a click.
- **Aisles and airflow** (ADR 0049). The rack's `front_aisle` (`cold` or `hot`; the rear faces
  the other one) names the aisle of each elevation (blue "Cold aisle", red "Hot aisle") and
  draws the rack from the side with the air going from the cold aisle to the hot one. Every
  device carries the server's airflow check (`airflow` of the rack contents): a device that takes
  its air in from the hot aisle has an amber dashed outline and an amber strip on its right edge,
  says "airflow: Reversed" in its tooltip and accessible name, and is listed with the reason above
  the elevations; the mounted table has an Airflow column (Correct, Reversed, Not checked). The
  floor plan draws the aisle tiles from the racks' `facing` and `front_aisle` (blue cold, red
  hot) and marks with `!` a tile that one rack says is cold and another hot; the racks table has
  a "Front aisle" column. A device's page has an "Airflow" card: rack, mounted face, the aisle of
  that face, the model's, the device's and its parts' airflow, the one used, and the check.
- A device whose chassis the library is not sure of (`variant_uncertain`, ADR 0048) says
  "variant not certain" in its tooltip, and its row in the mounted table links to the choice on
  its page; a model someone declared wins over the library's match by name.
- What the data does not say is shown, never hidden: no rack height means 42 U assumed (with a
  note), no device height means 1 U, no face means front, no position lists the device apart.
- A device that overlaps another on the same face, or sticks out of the rack, has a red outline, a
  `!` and a note in the table; two racks on one tile, or racks outside the room's size, are flagged.
- **Faces** (ADR 0042). A device shows its model's **front** image on the face it is mounted from (a
  rear-mounted switch shows its ports on the rear elevation) when the device-type
  library (or the operator's `devicetypes.extra_dir`) has one, stretched to its U box (a model that occupies no rack unit, a desktop NAS on a shelf, is not stretched:
  its picture keeps its proportions, centred in the shelf, [ADR 0068](../adr/0068-desktop-devices-on-a-rack-shelf.md)); else a
  generic face drawn for its `role`: drive bays for a server, rows of ports for a switch or a
  router, a few ports and a red band for a firewall, drive carriers for storage and NAS, outlets
  for a PDU, a display and a grille for a UPS, keystone jacks for a patch panel, a blank plate with
  grilles when the role is unknown. The other face of a full-depth device is its rear image,
  faded, when there is one, else the plain dashed block; a shallow device seen from behind is
  only its outline.
- **Health**: a strip on the left edge of each device, green ok, amber warning, red critical,
  grey unknown, with an amber or red outline for the last two. It is the worst of the device's
  `health` and of its parts' (`parts_health`: power supplies, fans, disks, modules the reader may
  read). Colour is never the only sign: the tooltip says name, range, model and health, the
  link's accessible name ends with the health when it is known, and the table has a Health column.
- Images are fetched with the session's token (`GET /api/v1/device-types/{slug}/{face}`, only
  that path is ever fetched with it), decoded with `createImageBitmap` and painted on a canvas
  inside the SVG: no `blob:` or `data:` URL, so `img-src 'self'` stands. A browser without
  `createImageBitmap`, or an image that does not load, gets the generic face.
- The elevation reads the rack's contents in one call (`GET /racks/{id}/contents`), whatever the
  number of devices.
- Known limits: at most 1000 devices per rack and 1000 racks per room are read (the page says when
  it is cut).

### Topology map

`/topology` opens on the **Map** tab; **Network** (the layer-2 graph below) is one tab away. Legacy
addresses (`site`, `rack`, `vlan` or `classes` without `view`) keep opening the Network view.

- **Levels** (ADR 0051, `GET /api/v1/topology/map`): all sites (with the Internet and the unplaced
  devices), a site (its rooms and areas), a room (its racks on the floor plan, plus the devices
  declared in no rack), a rack (its devices at their unit), the unplaced devices. `level=room` with
  a site id is the site floor. The address is `?level=&id=&sel=&rot=`; a bad address falls back to
  the world with a notice.
- **Drawing** (ADR 0066 and its "visual language" amendment): a ground plane with a grid that fades
  out; every block is a neutral product body (graphite in dark, off-white in light) with three faces
  lit from the back left (side faces darken towards the ground, tops catch a sheen), a contact shadow
  and a light rim. A site is a building (roof, window rows), a room a slab with low cut-away walls, its name painted
  on the floor and a mast its lines start from (arcs are raised over the walls of the rooms they pass), a rack of a room a cabinet (glass door, vents, one LED per device). A
  device's front shows its role: a switch's or patch panel's ports, a firewall's or router's ports and
  screen, a server's drive bays, storage bays, a PDU's outlets. At the rack level the rack is a cabinet
  with far panels and blanking plates over its empty units. The Internet and other places are round
  badges (a cloud, a site) at the end of their lines. **Health** is a status LED on the front of each
  block (a rack: its door LEDs) and a soft pulsing glow under what is critical, never a colour across a
  block; LEDs blink only for a warning or worse, and nothing pulses under `prefers-reduced-motion`. In a
  room, cables run along cable trays. In a rack, the devices that have a link are shown as they stand
  (ADR 0066, amendment "the rack as it stands"): one row each beside the rack, highest unit first
  (unit, role icon, name, model, health dot). Each hub (a switch, or whichever end owns the link),
  the Internet and each other place has a riser, a column beside the rows; a dot where a row meets a
  riser is a link (its colour is the speed, a red dot with a cross a link that is down, `xN` a bundle).
  Only hubs have a stub from their row to their riser, and the risers are ordered so that no line
  crosses another (a cycle of hubs that cannot be helped is drawn as a hop). Pointing at a dot shows
  its ports (one by each end) and the line in the accent colour, with its traffic; clicking it opens
  the link. Zoomed in, a row keeps its design size on screen; zoomed out it shrinks with the scene; a
  row and its slab are one item (pointing at either lights both); the others keep their unit. Hover lifts
  a block 2 px with an outline and dims what it is not linked to; selection outlines it in the accent
  colour. Colours are the `--trica-iso-*` tokens (every theme defines them); no inline style.
- **Text and framing**: names, captions and badges keep one size on screen whatever the zoom (the scene
  is rebuilt at a text scale, in steps, as the zoom changes). The view frames the level's blocks, not
  the floor, and never draws them bigger than 1.6 screen px per scene px, so a lone device keeps its
  size. A device's name stays under it (or one step lower) or waits until it is pointed at; zoomed out,
  a small healthy device keeps its name until pointed at; past 12 lines at a level, port names wait
  until a line is pointed at. The canvas takes the page's height, the controls and the keyboard hint
  float on it, and the legend is behind a "Legend" disclosure.
- **Lines** (ADR 0066): in a room and a rack, cables are smooth orthogonal paths with rounded corners
  that leave each device from its side; parallel lines are fanned out and a LAG is one bundle with a
  `xN` badge. Colour and width follow the speed class (100G and more, 25-40G, 10G, 2.5-5G, 1G, under
  1G, unknown). Port badges (`Et49/1`, `Gi0/1`) sit at both ends on hover, on selection and when the
  line is long enough. A down line is red and dashed with a cross, an unknown one grey and dotted (only
  when the map has some live state: with none, every line is drawn as running), a device uplink keeps
  its dash-dot-dot and arrow, a tunnel is a double line with a travelling pulse, an Internet access an
  arc to the cloud. Above rooms, lines stay raised arcs. The side panel of a line gives both ends
  (device, port), speed, the rate in each direction with its utilisation, the members and the
  confidence (no longer drawn as a dash style).
- **Moving**: click opens a place, and the next level flies in from where the place was on screen
  (going up backs out; none under `prefers-reduced-motion`); the `i` badge or Space selects (side panel); Enter opens; arrows
  move between places; Escape closes the panel, then goes up; `+ - 0`, wheel and drag zoom and pan;
  the two turn buttons rotate by quarter turns (`rot`). Lines are not focusable: the links table under
  the map (first 50 rows) opens each one in the panel.
- **Traffic**: with live data, each measured line carries a light streak running in each direction
  (an SMIL-animated dash offset; how often and how fast follow the rate class, as the old particles did,
  at most 8 streaks a lane), over a thin halo tinted by the utilisation; a line without a rate has none. At most 150 lanes, the busiest. Nothing moves with
  `prefers-reduced-motion`, with the "Animate the traffic" switch off, or when the page is hidden. The map
  is refreshed every 30 s when live data are on, never otherwise.
- **Device uplinks** (ADR 0051, amendment of #185). `uplinked_to` is drawn as an edge of its own
  medium, "Uplink (port unknown)": dash-dot-dot (the tunnel's is dash-dot), an arrowhead towards
  the uplink device, shifted off the arc a cable shares (see "Lines of one pair"), in the
  grey of an unmeasured line. It is drawn only when no port-level link the caller can read joins
  the two devices, and never measured (the panel says "An uplink names no port: there is nothing to
  measure."). The legend lists it only while one is drawn. The map has no export.
- **Lines of one pair** (ADR 0051, amendments of #195 and #196). Each medium has a fixed sideways
  shift off the arc its pair shares: cable (`physical`) and Internet access (`uplink`) 0, device
  uplink +8 px, tunnel -8 px on the other side; the measured lanes of a line follow its shift. An
  Internet access and a cable never share a pair (an access always ends at the Internet), so they
  share 0. Media that can share a pair are at least 8 px apart, over half the 14 px hit target. The
  legend lists the tunnel (dash-dot) and the device uplink only while one is drawn.
- **Chunk**: the map does not import the graph engine (`graph.ts`, Cytoscape); a test reads the
  sources and fails if it does.
- **Tests**: `src/topology/map/*.test.ts(x)` (geometry, layout, flows, navigation, address, page on the
  recorded API answers `testdata/map-api.json`; `uplinked.test.tsx` for the device uplink: arrowheads,
  dash, legend, table and panel in both languages with axe; `tunnel.test.tsx` for the lines of one pair: shifts,
  lanes, tunnel dash and legend entry, on global-level arcs; `scene.look.test.ts` for what each level draws;
  `route`, `speed`, `port`, `elevation`, `decor`, `labels` for the pure geometry; `scale.test.ts` for the text
  scale, the frame and names in a crowd; `look.health.test.ts` for health as an LED; `objects.test.tsx`
  for device fronts, the cabinet, the gate badges and dimming; `rack-elevation.test.ts` for the rack as it stands),
  `e2e/topology-look.spec.ts` (card order, bundle and port badges, traffic, LEDs), `e2e/topology-scale.spec.ts`
  (a name keeps its size on screen when zooming; a lone device is not blown up), `e2e/topology-map.spec.ts`
  (every level in both themes with axe and no CSP violation, drill by mouse and keyboard, the flight in
  and out between levels, the traffic sheen present (and no dots) and absent under reduced motion, a rack of 96 devices drawn in under a second, a device uplink drawn
  with its arrow, legend entry and table row).

### Topology: what the graph relies on

The schema has no `connected_to` or `link` relation; the page reads what it has (code wins):

| Relation | Becomes | Class |
|---|---|---|
| `cabled_to` (interface to interface) | a link | the relation's own confidence |
| `connects` (cable to interface, `end` a or b) | one link per cable that has exactly two interface ends | the weakest of its two ends |
| `neighbor_of` (LLDP adjacency) | a link | the relation's own confidence |
| `uplinked_to` (device to device, no port) | a device-level line, dash-dot with an arrow to the uplink, only when no visible port-level link joins the two devices (ADR 0062) | the relation's own confidence |
| `mounted_in`, `member_of` (interface to VLAN) | not drawn: they feed the rack and VLAN filters | |
| `member_of` (interface to interface: a port in an aggregate) | the members of one LAG between the same two devices are one line, "Po11 (2×10G)" | each member's own |

- **The canvas follows the theme** (the `--trica-graph-*` tokens); the exports stay on white
  paper with a fixed palette.
- **Three classes, never told apart by colour alone.** Declared: solid, thick, dark. Observed:
  dotted, blue. Deduced: dashed, amber, and its label says the level ("deduced, high"). The legend
  and the table say the same in words. An unknown confidence counts as deduced.
- **Deduced cables.** A deducer writes `cabled_to` with a `level` (`high`, `medium`, `low`) and an
  `evidence` (`lldp`, `lldp_one_sided`, `mac_table`) attribute (`internal/deduce`, ADR 0010). They
  are shown when present; without them the link is "deduced" with no level.
- **Uplinks** (ADR 0062). `uplinked_to` (the UniFi collector, ADR 0060) names the device another
  one reaches the network through and no port. It is drawn as one line between the two devices:
  dash-dot, an arrow towards the uplink, labelled "uplink (port unknown)", in the colour of its
  confidence; the legend has an entry only while one is drawn. Where a visible port-level line
  (cable, `cabled_to`, `neighbor_of`) already joins the same two devices there is no second line:
  the uplink is shown in that line's details, and a class filter that hides the port-level line
  brings the uplink back. The table lists every uplink with "port unknown" for each port; its
  "Show" button opens the line that carries it. The VLAN filter drops uplinks (a VLAN belongs to
  ports). An uplink is never measured: it has no live colour and no figures. The isometric map
  draws them too (see "Device uplinks" in the map section).
- **Nodes are devices.** A port on a chassis module belongs to the module's device. A link between
  two ports of one device is not drawn (counted in a note, kept in the table). A port whose device
  is not listed is a dashed grey node named by the start of its id. Several links between the same
  two devices of the same class (and level) are one line, labelled with their count.
- **Filters** (address: `site`, `rack`, `vlan`, `classes`): a link is kept if at least one end
  matches; the last class cannot be unticked; a value in the address that matches nothing is
  ignored. A VLAN is listed by its VID and its name when it has one (`201 MGMT`); two VLANs that
  would read alike (the same VID in two layer-2 domains) get their domain added (`201 MGMT (lab)`),
  so no two entries are the same ([ADR 0050](../adr/0050-vlan-layer2-domain.md)).
- **Keyboard**: the canvas takes no focus; the table below it lists every link with links to both
  devices, both ports and the cable, and a "Show" button that opens the same details as a click on
  the line (focus moves to them).
- **Details beside the drawing.** A click on a line opens its two ends, its speed, its traffic each
  way, its utilisation, the source and whether the data is stale; on an aggregate, a button (or a
  double click on the line) shows its member links one by one, and folds them back. A click on a
  device opens its health (the worst of its own `health` and its modules', power supplies' and
  fans'), its critical events (`log_critical_count`), its MLAG domain and a link to its page.
- **Devices** carry the icon of their role (served as files under `/topology-icons/<theme>/`,
  since `img-src 'self'` refuses `data:` URLs; `icons.test.ts` writes and checks them), a border
  by their worst health (green, amber, red; grey when unknown) and "⚠ n" for critical events. Two
  switches sharing `mlag_domain` are drawn inside one dashed box.
- **Live overlay (ADR 0041)**, when the server has a `live` block: `GET /api/v1/topology/live`
  every 30 s, in its own query (`useLiveTopology`); without it (`enabled: false`, or an older
  server answering 404) nothing changes and nothing more is asked. A line's width is its
  throughput on a logarithmic scale (1 px at 1 kb/s, 8 px at 100 Gb/s); its colour is its
  utilisation (neutral under 50 %, amber to 80 % or when partly down, red beyond, red with a bar at
  each end when down, grey when not measured), in the `--trica-graph-util-*` tokens; its line style
  still says its confidence. "↑ 3.2 Gb/s ↓ 1.1 Gb/s" shows under the pointer and on every line past
  a zoom of 1.8; ↑ is from the first device of the line's title. An aggregate without series of its
  own is the sum of its members. "Live data 12 s ago" above the drawing turns into "stale" when the
  server says so or after three refresh periods. "Animate the traffic" pulses the lines that carry
  traffic; it is off by default and cannot be turned on under `prefers-reduced-motion`. The table
  gains a "Live" column with the same figures in words. The exports draw what is on the screen,
  on white paper.
- **Size**: links are read 1000 per call, at most 10 000 per kind; the page says when it stopped.
  The ELK layout runs in the page: about 1.5 s for 200 devices and 520 links in Chromium.
- The page and its two libraries are a separate file (1.9 MB, 590 KB compressed), fetched when the
  page is opened.

### Exports

`Export PNG` and `Export PDF` on the rack elevation and on the topology. Built in the page, nothing
is sent anywhere, no change to the content security policy (the file is a `blob:` link made by
the page's own script).

- The rack sheet is drawn on a canvas, on white, with a fixed palette whatever the theme: both
  faces side by side, the title, and "Exported from trica on <date>". It carries the same model
  images (the bitmaps the page already fetched, so same origin and nothing new under the CSP),
  generic faces and health strips as the screen. The topology is Cytoscape's
  own image of the whole graph, on white, up to 16 million pixels (the ratio drops for a very large
  graph). The size does not depend on the screen: a Retina display gets the same file as any other
  (ADR 0038).
- The PDF is one page at the figure's size (1 CSS px = 0.75 pt, at most 200 inches a side).
  - **Topology: drawn as lines, boxes and text** (ADR 0037). The names and labels can be selected
    and searched, and the drawing stays sharp when zoomed. The font is Helvetica, which every PDF
    viewer has; characters outside Latin-1 are printed `?`. An uplink's line keeps its dash-dot
    pattern and label, and ends in an arrowhead on the box it points at (ADR 0062). The boxes are sized for that font, so the
    page is close to the screen but not identical.
  - **Rack: a picture**, the same sheet as the PNG in a JPEG: its text cannot be selected.
- Files are named `trica-rack-<name>.png` and `trica-topology-<date>.png`; a failure is said in
  words next to the buttons.

## Declaring the physical layout

What collectors cannot see is entered on the pages that show it (ADR 0039). The controls appear
for a caller who holds `propose` (`GET /me`); the API checks every write again.

| Where | What |
|---|---|
| `/rooms` | **Add a site**, **Add a room** (in a site or building chosen from the schema's parents) |
| `/rooms/<id>` | **Add a rack** in the room, on a floor tile (click a free tile: its X and Y are filled in); **Rename** and **Edit this room** (name, size, tile) |
| `/racks/<id>` | **Place a device** and a click on a free unit (its U and face are filled in) open a **dialog** (ADR 0052): a search among the devices in no rack (`GET /objects?mounted=false`; an absent one is marked; a toggle adds the devices mounted in other racks, which moves them), U, face (front or rear), height when nobody says it, whether it fits, and what the engine would do, previewed as you type; **Place** opens under a fresh preview. A device that would share rack space with another is refused here and the dialog offers the nearest free U or the same U on the other face. **Open full form** (and **Declare a device no collector sees**: a PDU, a UPS, a patch panel, a shelf) opens the form below the actions, which only warns about an overlap; **move a device by dragging it** to another unit (its outline follows the pointer, red over another device or out of the rack; Escape cancels), **Move** and **Turn** (mount it from the other face) in the table of mounted devices: a compact dialog opens on the new unit and face, previews at once, nothing is sent before **Move** / **Turn**; **Rename** and **Edit this rack** (name, height, floor tile, facing). **Rename** (also on a site's page) designates the object by id and sets its name; the dialog lists the other sources that give the current name (a declaration file keeps saying the old one: edit it too) and says the new name takes precedence over theirs; a name a sibling already carries is refused (409 `name-taken`, ADR 0067) |
| `/objects/<id>` of a device | **Rack placement**: where it is mounted and who said so; **Place in a rack** / **Move** (the form opens on the current rack, U and face), **Remove from this rack**. A device in no rack shows where it last was ("Last in r12 at U39, front, until …", from `GET /objects/{id}/placement-history`, ADR 0053) with **Put back in r12**: the dialog of ADR 0052 opens filled in and previewed, **Put back** sends it (two clicks); a rack that is absent is warned about, an old slot now taken is refused with the nearest free unit offered; **Place in another rack** opens the full form |
| `/objects/<id>` of a device in no rack | **Location**: the site, building or room a person placed it in and who said so; **Place in a site, building or room** / **Move to another place**, **Remove from this place** ([ADR 0058](../adr/0058-placing-devices-outside-racks.md)). A rack decides the site of a mounted device: its old places are shown as ignored and can still be withdrawn. When the places disagree on the site, a place is in another site than the rack, or a mounted device's racks are in two sites (the section then also appears for a device with nothing placed), it says so and links to the `location_conflict` discrepancies ([ADR 0061](../adr/0061-location-conflict-discrepancy.md)). The page of a site, building or room lists **Devices here**. The fleet groups such devices under their place |
| `/racks/<id>` (tray) | **Recently taken out of this rack** (ADR 0053, `GET /racks/{id}/removed`, newest 20) under the elevations: each device with where it was and when, **Put back** (the dialog, filled in) and a handle to drag onto a free unit of an elevation (free units light up; Escape cancels; the button is the keyboard path). A put back sent for approval marks the entry "Sent for approval" until the proposal is applied. Nothing is sent before the dialog's confirmation |
| `/objects/<id>` of a device whose chassis is not certain | **Device model** (ADR 0048): one radio button per candidate chassis, with its front painted, its name, height and depth; the chosen one's front and rear larger; the batch relates the device to that model (`instance_of`, the model by its slug). **Change the model** on a certain model for an administrator, and for the person whose declaration decides (their earlier choice is withdrawn, a colleague's is not). Needs `propose` on devices and on device models (`can_choose`) |
| `/objects/<id>` of a site, building, room, row or rack | **Edit**: its attributes from the schema; emptying a field withdraws your own value only |

- **Every write is a batch** sent to `POST /batches`, never anything else: partial (it adds or
  withdraws your claims, it never withdraws by omission), attributed by the server to
  `user:<subject>` (or the token's source) at `declared` confidence.
- **Preview first.** "Preview the change" sends the batch to `POST /batches/preview` and shows the
  engine's answer in words: what it creates, the values and links it opens or closes, its warnings,
  and the page's own. "Submit" exists only under a preview of the form as it is; changing the form
  drops the preview. The answer is said: **applied** (200, the pages are read again), **sent for
  approval** (202, with a link to the proposal), or the refusal (400, 403, 409, 422) with the
  server's words.
- **Checked before asking**: the position (U 1 at the bottom; half units when the schema's
  `mounted_in.position` is a float) and the top unit inside the rack's height, a positive height, a
  whole floor tile. **Said, not blocked**: an overlap on the same face (a full-depth device counts
  on both), a tile already holding a rack, a tile outside the room, a device whose height nobody
  says (checked and drawn as 1 U), a "new" device the engine recognises as one it has.
- **Heights**: a device's height is its model's (`device_type.u_height`); when it has no known
  model, the form asks for it and stores it on the device (`device.u_height`). A model of height 0
  (a desktop NAS) takes the device's own `u_height`, else the shelf its chassis needs from the
  model's `height_mm` (ADR 0068).
- **Moving** places the device in the new rack and withdraws *your* placement in the racks it
  leaves. A placement another source said (a collector, a colleague) stays: the form says so
  before anything is sent.
- Fields, enum values, units and labels come from `GET /schema`; nothing is offered for an
  attribute the schema does not have.
- Keyboard: free units, free tiles and dragging a device are pointer shortcuts only; the **Place a
  device** and **Add a rack** buttons, and **Move** and **Turn** in the rack's table, open the same
  forms. A form opens in the page, focus moves to its title, and
  the preview and the outcome take the focus when they arrive. A dialog (ADR 0052) is modal: the
  page behind is inert, the focus goes to its first field (the search, or the position), Tab stays
  inside, **Esc** or a click on the backdrop closes it without sending anything, and the focus
  returns to what opened it. Its outcome is a status line on the page ("Placed srv-02 at U12 in
  r12.") or, when the change goes for approval, "Sent for approval" with the proposal's link.

### Which aisle a rack faces

The rack page's "Aisles and airflow" card offers, to a caller who may propose and when the
registry has `rack.front_aisle`, one choice: "The front of this rack faces: the cold aisle | the
hot aisle | not set". It builds a partial batch on the rack by id (`declareFrontAisle`), previewed
then submitted like the other declarations. "Not set" withdraws only the caller's own claim; when
the value was said by someone else the page says so and has nothing to send.

## Keyboard and accessibility

- `/` or Ctrl+K (Cmd+K on macOS) focuses the search field from anywhere. `/` is a character while
  typing in a field; Ctrl/Cmd+K works there too.
- A skip link is the first tab stop. On every navigation focus moves to the content and the page
  title changes, so a screen-reader user knows where they landed.
- Status is text first (`observed`, `deduced`, `declared`, `failing`); colour only reinforces it.
- Tables keep their semantics (captions, `scope`); below 40 rem each row becomes a card with the
  column title before each value.
- Light, dark and system themes (the selector sets `data-theme` on `<html>`; "system" follows
  `prefers-color-scheme`, and dark is the default when nothing says otherwise). Reduced motion is
  respected. The sidebar folds into a rail of icons; the names stay for a screen reader and as
  tooltips. Tabs follow the ARIA pattern (arrows, Home, End).
- Language: English or French, chosen by the selector, remembered in `localStorage`, otherwise
  from the browser. Object and attribute labels come from the schema (`label.fr`).
- Checked in the tests: axe-core (WCAG 2.0, 2.1, 2.2 A and AA rules and best practices) on every
  page and on the interactive states, and the contrast ratio of every colour pair of both themes
  computed from the tokens in `src/styles/tokens.css`. In a real browser (Playwright, below) axe
  also checks rendered contrast on every page, in English and French. **Not checked**: real screen
  readers, phone layout. Firefox and WebKit run the same browser tests on demand only (ADR 0038).

## Administration: themes

`/admin/themes`, under an **Administration** group of the sidebar shown to holders of `admin`
only (the API refuses everyone else regardless): the theme in force and where it comes from, the
built-ins and the archives kept in the database with **Use** and **Delete** (confirmed; the
active one cannot be deleted), and a zip upload whose validation errors are listed as they come
back (422). When the deployment is `locked` the page says so and offers no choice. Using or
resetting a theme reloads the page, since the stylesheet is linked in the head
([themes](themes.md), ADR 0054).

## Signing in and permissions

The API takes bearer credentials only. The UI asks for one (an API token `trica_<id>_<secret>` or
an OIDC access token), keeps it in memory and in `sessionStorage` (gone when the tab closes), and
sends it as `Authorization: Bearer`. A 401 drops it and returns to the form. Cookies are not
used (`credentials: "omit"`).

**Single sign-on** (ADR 0019) appears when the server is configured with an OIDC provider: the
browser is a public client doing the authorisation code flow with PKCE (S256), with no client
secret. The API still verifies the bearer token itself. The page learns the provider from
`GET /ui-config.json` (`{"oidc": {"issuer", "client_id", "scopes", "bearer"}}` or `{"oidc": null}`;
unauthenticated, `no-store`, nothing secret). The pasted-token form stays below the SSO button.

Register in the provider (Keycloak): a **public** client (client authentication off), standard flow
on, PKCE method `S256`, valid redirect URI **`https://<host>/oidc/callback`**, and the UI's origin
under *Web origins* (the page calls the discovery and token endpoints itself). `bearer` is
`access_token` (default) or `id_token`: the API checks the audience of whichever is sent, so with
Keycloak either add an audience mapper to the access token or choose `id_token`.

An SSO session renews its token (ADR 0044): the page keeps the provider's refresh token in
`sessionStorage` and spends it a minute before each expiry, and once more when a call meets a 401
(the call is then replayed). A refusal by the provider ends the session; a network failure does
not. How long a reader stays signed in is therefore the provider's SSO session: with Keycloak,
*SSO Session Idle* and *SSO Session Max* of the realm, or the client's overrides under *Advanced*.

`GET /api/v1/me` returns the actions the caller holds (`read`, `propose`, `approve`, `admin`,
`desk.use`, `desk.admin`),
possibly none: it answers any authenticated caller, and the console shows "No access" to one
without `read`. The
UI shows **Approve** and **Reject** only to a caller who holds `approve`, only on pending
proposals, and asks for a confirmation. The decision is the API's: a 403 (a grant limited to a
type or site) or a 409 (someone decided first) is shown as the server wrote it. The declaring
controls (above) appear to a caller who holds `propose`. The UI never writes the inventory itself:
approving a proposal asks the engine to apply it, and a declaration is a batch the engine applies
or queues.

## The portal of the service desk

`/portal` is the portal of the service desk (ADR 0074): a page of its own for the people who
file requests, with a header and no sidebar, made for a phone too, in English and French. It is a
separate chunk and calls only `GET /api/v1/me`, `/ui-config.json` and `/api/v1/desk/`, which is
what the portal listener serves (ADR 0079).

`/ui-config.json` carries `"desk": {"portal_only", "console_url"}` when the server has a `desk`
block, and always on the portal listener (`portal_only: true`); without it there is no `desk` key.

- On the portal listener every address leads to the portal. The link to the console there is
  `desk.console_url`, for a caller who may read the inventory; without it there is no link.
- On the main listener a caller with `desk.use` and no `read` is taken to the portal; one with
  both gets the console, with a **Service desk** entry in its sidebar.
- A caller without `desk.use` is told once, at `/portal`, that they have no access.
- The portal is single sign-on only: its sign-in page has no field for a token.

**The home** (`/portal`) is a search field, what is going on and the types under their
categories (ADR 0085). The search filters per keystroke, client-side, over the list the server gave
(so over what the caller may file): title, description, category title and keywords in every
language, ignoring case and accents, every word having to be found. `/` focuses the field
(never on load); a polite status line announces the number of results. With no result the page says
so and links the `general` type when it is in the list. A card is one link stretched over the
card, with the kind (request or incident) in words. "What is going on" lists the five latest open
requests with their state and a link to all of them, and the numbers of approvals and tasks
waiting, from the existing `GET /desk/tickets`, `/desk/approvals` and `/desk/tasks`; each part
disappears when empty or when its call fails, and with nothing the block is absent. The block
is hidden while a search is typed. The order is title, search, what is going on, categories. A
reply of `GET /desk/types` without `categories` is read as an empty list.

**Filing** (`/portal/new/<type>`) draws the form of the type from `GET /desk/types/{type}`. The
grammar of the definitions has no condition on a question, so every question is asked. Amounts are
typed in units and sent in cents. **Check who will approve** asks `POST /desk/tickets/preview`,
which writes nothing; a changed answer forgets that preview. **Send the request** files with one
idempotency key per form, so a repeated click files once. Refusals of the server are shown on their
questions, with a summary that takes the focus. An `object` question lists the devices of the
person the request is for: one is already chosen, several are a choice, none says so; a text box
to describe the device is always there, and it stays when the list cannot be read. Where the
type lets the filer file on behalf, the colleague is found by typing 3 characters of a name or
address (an address the inventory does not know can still be typed); changing the colleague
empties the chosen device and reloads the list.

**A ticket** (`/portal/tickets/<key>`) shows the answers in words, the approval steps, the work and
the comments; a device shows its name, model, system and serial number as they were at filing, and links to `/objects/<id>` only in the console, for a reader who may read the inventory (`openable`). Every action is offered only when the server's `allowed` list or `may_decide` says so:
deciding a line (a rejection needs a reason), commenting (an internal note where `comment_internal`
is allowed), withdrawing (asked twice). A 409 reads the ticket again. **Approvals**
(`/portal/approvals`) lists what waits for the caller's decision; the decision is taken on the
ticket.

**Work** (`/portal/work`, listed to members of a desk group) is the unfinished tasks of the caller's
groups. On the ticket, each task offers what its own `allowed` list says. An external task shows the
exact text of the hand-off before the click, which names it by its digest: a text that changed
meanwhile is refused and shown again. The guide for users is [the service desk](../guides/service-desk.md).

## The API client

`web/openapi.json` is a snapshot of `GET /api/v1/openapi.json`; `src/api/schema.gen.ts` is
generated from it by `openapi-typescript`. After changing an endpoint:

```
make web-api-update   # re-exports the snapshot from the Go API, regenerates the types
```

Three tests fail when the Go API, the snapshot, the generated types and the client disagree
(`TestWebOpenAPISnapshotIsCurrent`, `src/api/schema.test.ts`). Test fixtures
(`src/test/fixtures.ts`) are anonymised (192.0.2.0/24, 198.51.100.0/24, `sw-a1`) and typed by the
generated schemas; they are written by hand, not recorded from a server.

One set is recorded: `src/topology/testdata/deduced-api.json` holds what the real API returns
(`GET /relations` and `GET /objects`) over cables the real deducer wrote, ids renamed.
`TestDeducedCablesReachTheTopologyAsWritten` fails when it drifts, and
`src/topology/deduced.test.ts` runs the topology model on it. After a change to the deducer or to
those endpoints:

```
TRICA_UPDATE_TOPOLOGY=1 go test ./internal/api -run DeducedCablesReachTheTopology
```

## Build, test, run

| Command | What |
|---|---|
| `make web-install` | `npm ci` from the lockfile |
| `make web` | install, lint, typecheck, generated-types check, tests, build, Go tests on the build |
| `make web-lint`, `web-typecheck`, `web-test`, `web-build`, `web-audit` | One step each |
| `make web-e2e` | Playwright (Chromium) on every page against `cmd/trica-e2e-server`; needs `make web-build` and, once, `npm --prefix web run e2e:install` (the `e2e` CI job does both) |
| `make web-e2e-browsers` | The same specs in Chromium, Firefox and WebKit; needs `make web-build` and, once, `npm --prefix web run e2e:install-browsers` (the `browsers` job of the `e2e` workflow, on demand) |
| `npm --prefix web run dev` | Vite dev server; `/api` is proxied to `TRICA_API` (default `http://127.0.0.1:8080`) |

Node 20.19 or newer (CI and the image use 22.23.3). `make web-build` writes `internal/web/dist`.

## Serving it (`internal/web`)

`web.New(fsys)` / `web.Default()` return an `http.Handler` for the server to mount at `/`
(`trica server` does, from `internal/wiring`, with `web.oidc` of the server configuration; a
build without the `webui` tag serves a placeholder page and logs a warning at start);
`web.NewWithConfig` / `web.DefaultWithConfig(web.Config{OIDC: ...})`
also serve `GET /ui-config.json` and add the issuer's origin to `connect-src`. An invalid
configuration is an error at start-up.

| Request | Answer |
|---|---|
| `/`, `/index.html`, any extensionless path (`/objects/<id>`) | `index.html`, `Cache-Control: no-cache`, ETag |
| `/assets/<name>-<hash>.<ext>` | The file, `Cache-Control: public, max-age=31536000, immutable` |
| Another existing file (`/favicon.svg`) | The file, `no-cache`, ETag |
| `/api`, `/api/...`, a missing file with an extension, a missing `/assets/...` | 404, never the shell (a stale hashed asset must fail, not load HTML as a script) |
| `/theme/theme.css`, `/theme/favicon`, `/theme/a/<sha256>/<file>` | With a theme configured: the theme's stylesheet (`no-cache`, ETag), icon and referenced files (`immutable`, sandboxing CSP). Public. Never the shell; a 404 when no theme is configured ([themes](themes.md)) |
| `/ui-config.json` | The sign-in configuration, JSON, `no-store`, no authentication |
| Methods other than GET and HEAD | 405 |

Every response carries `Content-Security-Policy: default-src 'none'; script-src 'self'; style-src
'self'; img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none';
form-action 'none'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `X-Frame-Options:
DENY`, `Referrer-Policy: no-referrer`, a restrictive `Permissions-Policy` and same-origin
opener/resource policies (with SSO configured, `connect-src` also lists the issuer's origin). The application therefore uses no inline script or style, no web font
and no remote origin; the tests enforce it.

With a theme configured (`web.theme`), the handler links `/theme/theme.css` last in the head of
`index.html` and points the icon at `/theme/favicon`; the page's CSP does not change, since the
theme's stylesheet, images and fonts are same-origin files. A theme restates the `--trica-*`
tokens of `tokens.css` with a heavier selector (`:root:root`), so it wins whatever the order
([ADR 0054](../adr/0054-ui-themes.md)). A stylesheet of the console must therefore read colours,
radii, fonts and the brand mark through tokens only.

Two builds: without a tag the binary embeds `internal/web/placeholder/index.html` (a page that says
the UI is not built in; `web.Built` is false); `go build -tags webui` embeds the real build. The
Dockerfile builds the UI in a Node stage and compiles with the tag, so the image ships the UI on
distroless.

## Browser tests (`web/e2e`)

`make web-e2e` runs Playwright (Chromium; `make web-e2e-browsers` adds Firefox and WebKit, ADR 0038) against `cmd/trica-e2e-server`: the real `internal/web`
handler with the built UI, a mock of `/api/v1` over an invented inventory (it previews batches and
answers a submitted one "queued as proposal 12", applying nothing but a chassis choice, ADR 0048), and a fake
OpenID provider on one self-signed TLS origin (`https://127.0.0.1:18443`, `TRICA_E2E_PORT` changes
it). The specs cover every page in English (and a rack page in French) with `@axe-core/playwright`
(WCAG 2.0 to 2.2 A and AA, contrast included), the full SSO flow with the provider verifying PKCE,
forged and refused callbacks, the pasted-token fallback, the CSP and `/ui-config.json`, rack
drawing, and the render time of a 48 U rack with 96 devices (budget: the median of five renders
after a warm-up render, each from a reloaded room page, under one second). The
topology specs check every kind of link, the filters, the table as keyboard path, PNG and PDF
downloads of the rack and of the graph (signature, size, pixels inked, no content-security-policy
violation), axe in English and French, and the time to draw 200 devices (budget: under 8 s from the
menu click, of which layout under 6 s). `declare.spec.ts` opens the placement dialog from a free
unit (the picker lists spare-01 and not sw-a1, the dialog is modal, Esc closes it and the focus returns),
places spare-01 through the engine preview to "sent for approval", declares a PDU in the full form, refuses a position outside a rack before sending, and
adds a rack from a free floor tile, with axe on the open forms. `faces.spec.ts` opens srv-p1, a
DL360 Gen9 8SFF in no rack: both faces painted, the spots of each state, the details on hover, the
arrow keys, the unplaced disk, axe and no CSP violation, in both themes. `pages.spec.ts` also covers the three Collectors pages (the mock describes a module with two
instances, the host agent and a module the UI has never heard of). `variants.spec.ts` opens
rack r22 (four Dell R330 the library matched to the generic model only): the device's tooltip says
the variant is not certain, the mounted table links to its page, the chooser shows the three
painted fronts, a choice is previewed and applied (the mock keeps this one declaration, one device
per browser engine), and the rack then draws the chosen face; the chooser of srv-v4 is checked with
axe and pictured in both themes.

`portal-shell.spec.ts` signs in to the portal on a phone-sized screen. There is no login form on
the fake provider: a test says who signs in with the cookie `e2e_user`.

## Not in this version

Selectable text in the rack PDF (it is a picture; the topology's is vector), patch-panel front/rear ports in the topology, saved queries, history ("which device had this
address on 3 March").
