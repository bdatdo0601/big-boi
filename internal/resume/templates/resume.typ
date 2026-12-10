#let payload = json(sys.inputs.at("data", default: "resume.json"))
#let doc = payload.doc
#let d = payload.density
#let header = doc.header
#let layout = doc.at("layout", default: (:))
#let show_icons = layout.at("showHeaderIcons", default: true)

#set page(
  paper: "us-letter",
  margin: (x: d.margin_x * 1in, y: d.margin_y * 1in),
)

#set text(
  font: ("Lato", "Helvetica Neue", "Arial"),
  size: d.font_size * 1pt,
  fill: black,
)

#set par(leading: d.leading * 1em, spacing: 0.45em, justify: false)
#set list(indent: 2pt, body-indent: 5pt, spacing: 0.35em, tight: true)
#show link: set text(fill: black)

#let icon_svgs = (
  email: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/></svg>`.text,
  github: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4"/><path d="M9 18c-4.51 2-5-2-7-2"/></svg>`.text,
  linkedin: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M16 8a6 6 0 0 1 6 6v7h-4v-7a2 2 0 0 0-2-2 2 2 0 0 0-2 2v7h-4v-7a6 6 0 0 1 6-6z"/><rect width="4" height="12" x="2" y="9"/><circle cx="4" cy="4" r="2"/></svg>`.text,
  website: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/></svg>`.text,
  phone: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6 19.79 19.79 0 0 1-3.07-8.67A2 2 0 0 1 4.11 2h3a2 2 0 0 1 2 1.72 12.84 12.84 0 0 0 .7 2.81 2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45 12.84 12.84 0 0 0 2.81.7A2 2 0 0 1 22 16.92z"/></svg>`.text,
  location: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 10c0 4.993-5.539 10.193-7.399 11.799a1 1 0 0 1-1.202 0C9.539 20.193 4 14.993 4 10a8 8 0 0 1 16 0"/><circle cx="12" cy="10" r="3"/></svg>`.text,
  link: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>`.text,
)

#let render_contact(kind, label, url) = {
  let icon = if show_icons {
    let svg = icon_svgs.at(kind, default: icon_svgs.link)
    [#box(baseline: 18%, image(bytes(svg), format: "svg", height: 0.85em))#h(3pt)]
  } else {
    []
  }
  let body = if url != "" {
    link(url)[#label]
  } else {
    [#label]
  }
  [#icon#body]
}

#let section_heading(title) = {
  block(
    width: 100%,
    above: (d.section_gap + 4.0) * 1pt,
    below: 3.5pt,
    inset: (bottom: 2.5pt),
    stroke: (bottom: 1pt + black),
    sticky: true,
    align(center)[
      #text(size: (d.font_size + 0.4) * 1pt, weight: "bold", tracking: 0.06em, upper(title))
    ],
  )
}

#let section_has_content(sec) = {
  if not sec.at("visible", default: true) {
    return false
  }
  let kind = sec.at("kind", default: "")
  if kind == "text" {
    return sec.at("body", default: "").trim() != ""
  } else if kind == "key_value" {
    return sec.at("keyValues", default: ()).len() > 0
  } else if kind == "entries" {
    return sec.at("entries", default: ()).len() > 0
  } else if kind == "education" {
    return sec.at("education", default: ()).len() > 0
  } else if kind == "compact_list" {
    return sec.at("compactItems", default: ()).len() > 0
  }
  return false
}

// Header
#block(width: 100%, below: 2pt)[
  #align(center)[
    #text(size: (d.font_size + 7.5) * 1pt, weight: "bold", tracking: 0.04em, upper(header.at("name", default: "")))
    #let hdr_label = header.at("label", default: "")
    #if hdr_label != "" [
      #v(1.5pt)
      #text(size: d.font_size * 1pt, hdr_label)
    ]
    #let contact_items = ()
    #let email = header.at("email", default: "")
    #let phone = header.at("phone", default: "")
    #let location = header.at("location", default: "")
    #if email != "" {
      contact_items.push(render_contact("email", email, "mailto:" + email))
    }
    #for item in header.at("links", default: ()) {
      let k = item.at("kind", default: "link")
      let lbl = item.at("label", default: "")
      let u = item.at("url", default: "")
      if lbl != "" and not (k == "email" and lbl == email) and not (k == "phone" and lbl == phone) and not (k == "location" and lbl == location) {
        contact_items.push(render_contact(k, lbl, u))
      }
    }
    #if phone != "" {
      contact_items.push(render_contact("phone", phone, ""))
    }
    #if location != "" {
      contact_items.push(render_contact("location", location, ""))
    }
    #if contact_items.len() > 0 [
      #v(2pt)
      #text(size: (d.font_size - 0.7) * 1pt)[#contact_items.join([#h(5pt) | #h(5pt)])]
    ]
  ]
]

// Ordered sections
#for sec in doc.at("sections", default: ()) {
  if section_has_content(sec) {
    let sec_id = sec.at("id", default: "")
    let sec_title = sec.at("title", default: "")
    let kind = sec.at("kind", default: "")

    context [#metadata((
      kind: "section_start",
      id: sec_id,
      title: sec_title,
      page: here().page(),
      y_pt: here().position().y.pt(),
    )) <resume-metric>]

    section_heading(sec_title)

    if kind == "text" {
      text(size: (d.font_size - 0.2) * 1pt, sec.at("body", default: ""))
    } else if kind == "key_value" {
      let kvs = sec.at("keyValues", default: ())
      grid(
        columns: (auto, 1fr),
        column-gutter: 10pt,
        row-gutter: 2.5pt,
        ..kvs.map(kv => (
          text(size: (d.font_size - 0.3) * 1pt, weight: "bold")[#kv.at("label", default: ""):],
          text(size: (d.font_size - 0.3) * 1pt, kv.at("values", default: ()).join(", ")),
        )).flatten()
      )
    } else if kind == "entries" {
      let entries = sec.at("entries", default: ())
      for (idx, ent) in entries.enumerate() {
        let title = ent.at("title", default: "")
        let subtitle = ent.at("subtitle", default: "")
        let loc = ent.at("location", default: "")
        let date_range = ent.at("dateRange", default: "")
        let url = ent.at("url", default: "")
        let summary = ent.at("summary", default: "")
        let bullets = ent.at("bullets", default: ())

        let left_parts = ()
        if url != "" {
          left_parts.push(strong(link(url)[#title]))
        } else {
          left_parts.push(strong(title))
        }
        if subtitle != "" {
          left_parts.push([#subtitle])
        }
        if loc != "" {
          left_parts.push([#loc])
        }

        grid(
          columns: (1fr, auto),
          column-gutter: 8pt,
          text(size: d.font_size * 1pt)[#left_parts.join([ | ])],
          text(size: (d.font_size - 0.3) * 1pt, style: "italic", date_range),
        )
        if summary != "" {
          v(1.2pt)
          text(size: (d.font_size - 0.3) * 1pt, summary)
        }
        if bullets.len() > 0 {
          v(1.2pt)
          list(..bullets.map(b => list.item(text(size: (d.font_size - 0.3) * 1pt, b))))
        }
        if idx < entries.len() - 1 {
          v((d.entry_gap + 0.8) * 1pt)
        }
      }
    } else if kind == "education" {
      let eds = sec.at("education", default: ())
      for (idx, edu) in eds.enumerate() {
        let study = edu.at("studyType", default: "")
        let area = edu.at("area", default: "")
        let inst = edu.at("institution", default: "")
        let date_range = edu.at("dateRange", default: "")
        let gpa = edu.at("gpa", default: "")
        let minors = edu.at("minors", default: ())
        let courses = edu.at("courses", default: ())

        let deg = if study != "" and area != "" {
          [#study: #area]
        } else if study != "" {
          [#study]
        } else {
          [#area]
        }

        grid(
          columns: (1fr, auto),
          column-gutter: 8pt,
          text(size: d.font_size * 1pt)[*#deg*#if inst != "" [ | #inst]],
          text(size: (d.font_size - 0.3) * 1pt, style: "italic", date_range),
        )
        if minors.len() > 0 or gpa != "" {
          v(1.2pt)
          grid(
            columns: (1fr, auto),
            column-gutter: 8pt,
            text(size: (d.font_size - 0.3) * 1pt, style: "italic")[#if minors.len() > 0 [Minors: #minors.join(" & ")]],
            text(size: (d.font_size - 0.3) * 1pt, style: "italic")[#if gpa != "" [GPA: #gpa]],
          )
        }
        if courses.len() > 0 {
          v(1.2pt)
          text(size: (d.font_size - 0.4) * 1pt)[*Coursework:* #courses.join(", ")]
        }
        if idx < eds.len() - 1 {
          v((d.entry_gap + 0.8) * 1pt)
        }
      }
    } else if kind == "compact_list" {
      let items = sec.at("compactItems", default: ())
      for (idx, item) in items.enumerate() {
        let title = item.at("title", default: "")
        let entity = item.at("entity", default: "")
        let detail = item.at("detail", default: "")
        let date = item.at("date", default: "")

        let right_parts = ()
        if detail != "" {
          right_parts.push(text(size: (d.font_size - 0.3) * 1pt, detail))
        }
        if date != "" {
          right_parts.push(text(size: (d.font_size - 0.3) * 1pt, style: "italic", date))
        }

        grid(
          columns: (1fr, auto),
          column-gutter: 8pt,
          text(size: d.font_size * 1pt)[*#title*#if entity != "" [ | #entity]],
          right_parts.join([ | ]),
        )
        if idx < items.len() - 1 {
          v(1.5pt)
        }
      }
    }

    context [#metadata((
      kind: "section_end",
      id: sec_id,
      title: sec_title,
      page: here().page(),
      y_pt: here().position().y.pt(),
    )) <resume-metric>]
  }
}

#context [#metadata((
  kind: "doc_end",
  pages: counter(page).final().first(),
  page: here().page(),
  y_pt: here().position().y.pt(),
  page_h_pt: page.height.pt(),
  margin_y_pt: d.margin_y * 72.0,
)) <resume-metric>]
