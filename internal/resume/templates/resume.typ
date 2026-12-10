#let payload = json(sys.inputs.at("data", default: "resume.json"))
#let data = payload.resume
#let d = payload.density

#set page(
  paper: "us-letter",
  margin: (x: d.margin_x * 1in, y: d.margin_y * 1in),
)

#set text(
  font: ("Inter", "Helvetica Neue", "Liberation Sans", "DejaVu Sans", "Arial"),
  size: d.font_size * 1pt,
  fill: rgb("#111827"),
)

#set par(leading: d.leading * 1em, justify: false)

#let section(title) = {
  v(d.section_gap * 1pt)
  text(size: (d.font_size + 0.6) * 1pt, weight: "bold", tracking: 0.04em, fill: rgb("#0f172a"), upper(title))
  v(-4pt)
  line(length: 100%, stroke: 0.6pt + rgb("#cbd5e1"))
  v(2pt)
}

// Header
#align(center)[
  #text(size: (d.font_size + 6.0) * 1pt, weight: "bold", data.basic.name) \
  #text(size: (d.font_size + 0.6) * 1pt, fill: rgb("#475569"), data.basic.label) \
  #text(size: (d.font_size - 0.8) * 1pt, fill: rgb("#334155"))[
    #let header_parts = ()
    #let loc = (data.basic.location.city, data.basic.location.region).filter(s => s != "").join(", ")
    #if loc != "" { header_parts.push([#loc]) }
    #if data.basic.email != "" { header_parts.push([#data.basic.email]) }
    #if data.basic.website != "" { header_parts.push([#link(data.basic.website)[#data.basic.website]]) }
    #for profile in data.basic.profiles {
      header_parts.push([#link(profile.url)[#profile.network: #profile.username]])
    }
    #header_parts.join([#h(6pt) | #h(6pt)])
  ]
]

#if data.basic.summary != "" [
  #section("Summary")
  #text(size: (d.font_size - 0.4) * 1pt, data.basic.summary)
]

#if data.work.len() > 0 [
  #section("Experience")
  #for item in data.work [
    #grid(
      columns: (1fr, auto),
      [*#item.position* — #item.company],
      text(size: (d.font_size - 0.7) * 1pt, fill: rgb("#475569"))[#item.startDate -- #item.endDate],
    )
    #if item.summary != "" [
      #text(size: (d.font_size - 0.9) * 1pt, style: "italic", fill: rgb("#475569"), item.summary) \
    ]
    #for bullet in item.highlights [
      - #bullet
    ]
    #v(d.entry_gap * 1pt)
  ]
]

#if data.projects.len() > 0 [
  #section("Projects")
  #for proj in data.projects [
    #grid(
      columns: (1fr, auto),
      [*#proj.name*],
      text(size: (d.font_size - 0.7) * 1pt, fill: rgb("#475569"))[#proj.startDate -- #proj.endDate],
    )
    #text(size: (d.font_size - 0.6) * 1pt, proj.description)
    #for bullet in proj.highlights [
      - #bullet
    ]
    #v(d.entry_gap * 1pt)
  ]
]

#if data.skills.len() > 0 [
  #section("Skills")
  #for skill in data.skills [
    *#skill.name:* #skill.keywords.join(", ") \
  ]
]

#if data.education.len() > 0 [
  #section("Education")
  #for edu in data.education [
    #grid(
      columns: (1fr, auto),
      [*#edu.studyType in #edu.area* — #edu.institution#if edu.gpa != "" [ (GPA: #edu.gpa)]],
      text(size: (d.font_size - 0.7) * 1pt, fill: rgb("#475569"))[#edu.startDate -- #edu.endDate],
    )
  ]
]

#if data.awards.len() > 0 or data.custom.affiliations.len() > 0 [
  #section("Awards & Affiliations")
  #for aw in data.awards [
    #grid(
      columns: (1fr, auto),
      [*#aw.title* — #aw.entity],
      text(size: (d.font_size - 0.7) * 1pt, fill: rgb("#475569"))[#aw.year],
    )
  ]
  #for af in data.custom.affiliations [
    #grid(
      columns: (1fr, auto),
      [*#af.title* — #af.entity],
      text(size: (d.font_size - 0.7) * 1pt, fill: rgb("#475569"))[#af.year],
    )
  ]
]
