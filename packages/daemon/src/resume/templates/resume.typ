#let data = json(sys.inputs.at("data", default: "resume.json"))

#set page(
  paper: "a4",
  margin: (x: 12mm, y: 11mm),
)

#set text(
  font: ("Inter", "Helvetica Neue", "Arial"),
  size: 9.2pt,
  fill: rgb("#111827"),
)

#set par(leading: 0.55em, justify: false)

#let section(title) = {
  v(5pt)
  text(size: 10pt, weight: "bold", tracking: 0.04em, fill: rgb("#0f172a"), upper(title))
  v(-5pt)
  line(length: 100%, stroke: 0.6pt + rgb("#cbd5e1"))
  v(2pt)
}

// Header
#align(center)[
  #text(size: 16pt, weight: "bold", data.basic.name) \
  #text(size: 10pt, fill: rgb("#475569"), data.basic.label) \
  #text(size: 8.5pt, fill: rgb("#334155"))[
    #data.basic.location.city, #data.basic.location.region
    #h(6pt) | #h(6pt) #data.basic.email
    #h(6pt) | #h(6pt) #link(data.basic.website)[#data.basic.website]
    #for profile in data.basic.profiles [
      #h(6pt) | #h(6pt) #link(profile.url)[#profile.network: #profile.username]
    ]
  ]
]

#if data.basic.summary != "" [
  #section("Summary")
  #text(size: 8.8pt, data.basic.summary)
]

#if data.work.len() > 0 [
  #section("Experience")
  #for item in data.work [
    #grid(
      columns: (1fr, auto),
      [*#item.position* — #item.company],
      text(size: 8.5pt, fill: rgb("#475569"))[#item.startDate -- #item.endDate],
    )
    #if item.summary != "" [
      #text(size: 8.3pt, style: "italic", fill: rgb("#475569"), item.summary) \
    ]
    #for bullet in item.highlights [
      - #bullet
    ]
    #v(2pt)
  ]
]

#if data.projects.len() > 0 [
  #section("Projects")
  #for proj in data.projects [
    #grid(
      columns: (1fr, auto),
      [*#proj.name*],
      text(size: 8.5pt, fill: rgb("#475569"))[#proj.startDate -- #proj.endDate],
    )
    #text(size: 8.6pt, proj.description)
    #for bullet in proj.highlights [
      - #bullet
    ]
    #v(2pt)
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
      [*#edu.studyType in #edu.area* — #edu.institution (GPA: #edu.gpa)],
      text(size: 8.5pt, fill: rgb("#475569"))[#edu.startDate -- #edu.endDate],
    )
  ]
]
