#!/usr/bin/env python3
"""Generate docs/presentation-bits.pptx from docs/presentation.typ content,
using the docs/templates/presentation.pptx as the visual template.
"""
import copy
import glob
import os
import cairosvg
from pptx import Presentation
from pptx.util import Emu, Pt
from pptx.dml.color import RGBColor
from pptx.enum.text import PP_ALIGN, MSO_ANCHOR
from pptx.enum.shapes import MSO_SHAPE
from pptx.oxml.ns import qn

TEMPLATE = "docs/templates/presentation.pptx"
OUT = "docs/presentation-bits.pptx"

# ─── palette (from presentation.typ) ───
NAVY = RGBColor(0x1F, 0x3A, 0x5F)
MAROON = RGBColor(0x7A, 0x23, 0x38)
INK = RGBColor(0x1C, 0x25, 0x30)
INK2 = RGBColor(0x4A, 0x55, 0x68)
INK3 = RGBColor(0x8A, 0x94, 0xA3)
PANEL = RGBColor(0xF4, 0xF6, 0xF9)
PBORDER = RGBColor(0xD3, 0xDA, 0xE3)
CSA_C = RGBColor(0x39, 0x49, 0xAB)
DD_C = RGBColor(0x00, 0x69, 0x5C)
DB_C = RGBColor(0x6A, 0x1B, 0x9A)
CV_C = RGBColor(0xA1, 0x5C, 0x07)
FE_C = RGBColor(0xB3, 0x26, 0x1E)
CDR_C = RGBColor(0x1B, 0x6B, 0x3A)
GOOD = RGBColor(0x1B, 0x6B, 0x3A)
WHITE = RGBColor(0xFF, 0xFF, 0xFF)

SLIDE_W = Emu(9144000)
SLIDE_H = Emu(6858000)
CONTENT_TOP = Emu(1480000)
CONTENT_BOTTOM = Emu(6280000)
MARGIN = Emu(400000)
CONTENT_W = SLIDE_W - 2 * MARGIN

prs = Presentation(TEMPLATE)
LAYOUT_TITLE = prs.slide_masters[0].slide_layouts[0]
LAYOUT_TITLE_CONTENT = prs.slide_masters[0].slide_layouts[1]
LAYOUT_SECTION = prs.slide_masters[0].slide_layouts[2]
LAYOUT_TITLE_ONLY = prs.slide_masters[0].slide_layouts[5]
LAYOUT_BLANK = prs.slide_masters[0].slide_layouts[6]

TOTAL_SLIDES = 24


def _ensure_chart_pngs():
    """The evaluation-visualizations slide embeds the SVG charts as PNGs
    (python-pptx can't place vector SVG directly on a slide)."""
    for svg_path in glob.glob("docs/charts/*.svg"):
        png_path = svg_path.replace(".svg", ".png")
        if not os.path.exists(png_path) or os.path.getmtime(svg_path) > os.path.getmtime(png_path):
            cairosvg.svg2png(url=svg_path, write_to=png_path, scale=3)


_ensure_chart_pngs()

# ─── Extract branding assets (logo, bottom stripe) embedded in the template so
# they can be reused on layouts that don't carry them natively (Title Slide,
# Section Header). "Title and Content" already includes all three natively. ───
import tempfile

_ASSET_DIR = tempfile.mkdtemp(prefix="ocm_pptx_assets_")


def _extract_layout_pictures():
    layout1 = prs.slide_masters[0].slide_layouts[1]
    assets = {}
    for sh in layout1.shapes:
        if sh.shape_type == 13:  # PICTURE
            img = sh.image
            key = None
            if abs(sh.top - 6466115) < 5000:
                key = "bottom_stripe"
            elif abs(sh.top - 1295791) < 5000:
                key = "separator"
            elif abs(sh.left - 7559040) < 5000:
                key = "logo_small"
            if key:
                path = f"{_ASSET_DIR}/{key}.{img.ext}"
                with open(path, "wb") as f:
                    f.write(img.blob)
                assets[key] = (path, sh.left, sh.top, sh.width, sh.height)
    return assets


def _extract_big_logo():
    # The template's example Title Slide (slide index 0) carries a larger,
    # standalone crest+wordmark logo not present on any layout.
    tmp_prs = Presentation(TEMPLATE)
    s = tmp_prs.slides[0]
    for sh in s.shapes:
        if sh.shape_type == 13:
            img = sh.image
            path = f"{_ASSET_DIR}/big_logo.{img.ext}"
            with open(path, "wb") as f:
                f.write(img.blob)
            return path
    return None


BRAND_ASSETS = _extract_layout_pictures()
BIG_LOGO_PATH = _extract_big_logo()


def add_brand_chrome(slide, include_separator=True):
    """Manually add logo + bottom stripe (+ optional separator) to slides whose
    layout doesn't natively carry the template's branding (e.g. Section Header)."""
    if "bottom_stripe" in BRAND_ASSETS:
        path, left, top, width, height = BRAND_ASSETS["bottom_stripe"]
        slide.shapes.add_picture(path, Emu(left), Emu(top), width=Emu(width), height=Emu(height))
    if "logo_small" in BRAND_ASSETS:
        path, left, top, width, height = BRAND_ASSETS["logo_small"]
        slide.shapes.add_picture(path, Emu(left), Emu(top), width=Emu(width), height=Emu(height))
    if include_separator and "separator" in BRAND_ASSETS:
        path, left, top, width, height = BRAND_ASSETS["separator"]
        slide.shapes.add_picture(path, Emu(left), Emu(top), width=Emu(width), height=Emu(height))


def remove_existing_slides():
    xml_slides = prs.slides._sldIdLst
    slides = list(xml_slides)
    for sld in slides:
        rId = sld.get(qn("r:id"))
        prs.part.drop_rel(rId)
        xml_slides.remove(sld)


def add_slide(layout):
    return prs.slides.add_slide(layout)


def set_title(slide, text, size=26):
    title_ph = slide.shapes.title
    title_ph.text_frame.text = text
    for para in title_ph.text_frame.paragraphs:
        for run in para.runs:
            run.font.size = Pt(size)
            run.font.bold = True
            run.font.color.rgb = INK
    return title_ph


def eyebrow(slide, text="OCM — OPERATIONAL COMPLEXITY METER"):
    box = slide.shapes.add_textbox(MARGIN, Emu(320000), CONTENT_W, Emu(260000))
    tf = box.text_frame
    tf.word_wrap = True
    p = tf.paragraphs[0]
    r = p.add_run()
    r.text = text
    r.font.size = Pt(10)
    r.font.bold = True
    r.font.color.rgb = NAVY
    return box


def footer(slide, page_num):
    line = slide.shapes.add_connector(1, MARGIN, Emu(6300000), SLIDE_W - MARGIN, Emu(6300000))
    line.line.color.rgb = PBORDER
    line.line.width = Pt(0.75)
    box = slide.shapes.add_textbox(MARGIN, Emu(6330000), CONTENT_W, Emu(280000))
    tf = box.text_frame
    tbl = tf.paragraphs[0]
    tbl.alignment = PP_ALIGN.LEFT
    r = tbl.add_run()
    r.text = "Aabid Ali Sofi"
    r.font.size = Pt(8)
    r.font.color.rgb = INK3
    box2 = slide.shapes.add_textbox(MARGIN, Emu(6330000), CONTENT_W, Emu(280000))
    tf2 = box2.text_frame
    p2 = tf2.paragraphs[0]
    p2.alignment = PP_ALIGN.CENTER
    r2 = p2.add_run()
    r2.text = "Operational Complexity Meter"
    r2.font.size = Pt(8)
    r2.font.color.rgb = INK3
    box3 = slide.shapes.add_textbox(MARGIN, Emu(6330000), CONTENT_W, Emu(280000))
    tf3 = box3.text_frame
    p3 = tf3.paragraphs[0]
    p3.alignment = PP_ALIGN.RIGHT
    r3 = p3.add_run()
    r3.text = f"{page_num} / {TOTAL_SLIDES}"
    r3.font.size = Pt(8)
    r3.font.color.rgb = INK3


def content_slide(title, page_num, eyebrow_text=None):
    slide = add_slide(LAYOUT_TITLE_CONTENT)
    set_title(slide, title, size=24)
    # Remove the unused "Content Placeholder" (idx=1) inherited from the layout —
    # we lay out all body content manually. Keeping the layout (rather than
    # "Title Only") preserves the template's branding: logo, separator line,
    # and bottom accent stripe, which "Title Only" lacks.
    for ph in list(slide.placeholders):
        if ph.placeholder_format.idx == 1:
            ph._element.getparent().remove(ph._element)
    footer(slide, page_num)
    return slide


def add_panel(slide, left, top, width, height, title=None, color=NAVY, body_lines=None,
              title_size=12, body_size=11, mono=False, line_spacing=1.12):
    """A left-accent-rule panel box, similar to typ's panel-box()."""
    rect = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, left, top, width, height)
    rect.fill.solid()
    rect.fill.fore_color.rgb = PANEL
    rect.line.color.rgb = PBORDER
    rect.line.width = Pt(0.75)
    rect.shadow.inherit = False
    accent = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, left, top, Emu(38000), height)
    accent.fill.solid()
    accent.fill.fore_color.rgb = color
    accent.line.fill.background()
    accent.shadow.inherit = False

    tf = rect.text_frame
    tf.word_wrap = True
    tf.vertical_anchor = MSO_ANCHOR.TOP
    tf.margin_left = Emu(140000)
    tf.margin_right = Emu(100000)
    tf.margin_top = Emu(80000)
    tf.margin_bottom = Emu(80000)
    first = True
    if title:
        p = tf.paragraphs[0]
        p.alignment = PP_ALIGN.LEFT
        r = p.add_run()
        r.text = title
        r.font.size = Pt(title_size)
        r.font.bold = True
        r.font.color.rgb = color
        first = False
    for line in (body_lines or []):
        text, kwargs = (line, {}) if isinstance(line, str) else line
        p = tf.paragraphs[0] if first else tf.add_paragraph()
        first = False
        p.alignment = PP_ALIGN.LEFT
        p.line_spacing = line_spacing
        bullet = kwargs.get("bullet", True)
        bold = kwargs.get("bold", False)
        color_override = kwargs.get("color", INK2)
        size = kwargs.get("size", body_size)
        r = p.add_run()
        r.text = ("• " if bullet else "") + text
        r.font.size = Pt(size)
        r.font.bold = bold
        r.font.color.rgb = color_override
        if mono or kwargs.get("mono"):
            r.font.name = "Consolas"
    return rect


def add_textbox(slide, left, top, width, height, lines, align=PP_ALIGN.LEFT, anchor=None):
    box = slide.shapes.add_textbox(left, top, width, height)
    tf = box.text_frame
    tf.word_wrap = True
    if anchor:
        tf.vertical_anchor = anchor
    first = True
    for line in lines:
        text, kwargs = (line, {}) if isinstance(line, str) else line
        p = tf.paragraphs[0] if first else tf.add_paragraph()
        first = False
        p.alignment = kwargs.get("align", align)
        p.line_spacing = kwargs.get("line_spacing", 1.15)
        bullet = kwargs.get("bullet", False)
        r = p.add_run()
        r.text = ("• " if bullet else "") + text
        r.font.size = Pt(kwargs.get("size", 13))
        r.font.bold = kwargs.get("bold", False)
        r.font.italic = kwargs.get("italic", False)
        r.font.color.rgb = kwargs.get("color", INK2)
        if kwargs.get("mono"):
            r.font.name = "Consolas"
    return box


def add_callout(slide, left, top, width, height, text, color=NAVY, size=12):
    rect = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, left, top, width, height)
    rect.fill.solid()
    rect.fill.fore_color.rgb = PANEL
    rect.line.color.rgb = PBORDER
    rect.line.width = Pt(0.75)
    rect.shadow.inherit = False
    accent = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, left, top, Emu(45000), height)
    accent.fill.solid()
    accent.fill.fore_color.rgb = color
    accent.line.fill.background()
    accent.shadow.inherit = False
    tf = rect.text_frame
    tf.word_wrap = True
    tf.vertical_anchor = MSO_ANCHOR.MIDDLE
    tf.margin_left = Emu(160000)
    p = tf.paragraphs[0]
    r = p.add_run()
    r.text = text
    r.font.size = Pt(size)
    r.font.italic = True
    r.font.color.rgb = INK
    return rect


def add_table(slide, left, top, width, height, headers, rows, col_widths=None,
              header_size=11, body_size=10.5, align_cols=None):
    n_rows = len(rows) + 1
    n_cols = len(headers)
    gtable = slide.shapes.add_table(n_rows, n_cols, left, top, width, height).table
    if col_widths:
        total = sum(col_widths)
        for i, w in enumerate(col_widths):
            gtable.columns[i].width = Emu(int(width * (w / total)))
    # style header row
    for j, h in enumerate(headers):
        cell = gtable.cell(0, j)
        cell.text = h
        cell.fill.solid()
        cell.fill.fore_color.rgb = WHITE
        for p in cell.text_frame.paragraphs:
            p.alignment = PP_ALIGN.LEFT if not align_cols else align_cols[j]
            for r in p.runs:
                r.font.bold = True
                r.font.size = Pt(header_size)
                r.font.color.rgb = NAVY
    for i, row in enumerate(rows, start=1):
        for j, val in enumerate(row):
            cell = gtable.cell(i, j)
            cell.fill.solid()
            cell.fill.fore_color.rgb = WHITE if i % 2 else PANEL
            text = val
            bold = False
            if isinstance(val, tuple):
                text, bold = val
            cell.text = str(text)
            for p in cell.text_frame.paragraphs:
                p.alignment = PP_ALIGN.LEFT if not align_cols else align_cols[j]
                for r in p.runs:
                    r.font.size = Pt(body_size)
                    r.font.bold = bold
                    r.font.color.rgb = INK2 if not bold else INK
    # remove default banding/style -> keep it plain via tbl style id (leave default)
    return gtable


def add_picture_fit(slide, path, left, top, max_w, max_h, caption=None):
    from PIL import Image
    with Image.open(path) as im:
        iw, ih = im.size
    ratio = min(max_w / iw, max_h / ih)
    w, h = int(iw * ratio), int(ih * ratio)
    x = left + (max_w - w) // 2
    y = top + (max_h - h) // 2
    pic = slide.shapes.add_picture(path, x, y, width=Emu(w), height=Emu(h))
    rect = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, x, y, Emu(w), Emu(h))
    rect.fill.background()
    rect.line.color.rgb = PBORDER
    rect.line.width = Pt(0.75)
    rect.shadow.inherit = False
    if caption:
        cap_top = top + max_h + Emu(20000)
        box = slide.shapes.add_textbox(left, cap_top, max_w, Emu(260000))
        tf = box.text_frame
        tf.word_wrap = True
        p = tf.paragraphs[0]
        p.alignment = PP_ALIGN.CENTER
        r = p.add_run()
        r.text = caption
        r.font.size = Pt(10)
        r.font.italic = True
        r.font.color.rgb = INK3
    return pic


def metric_label(name):
    colors = {
        "CSA": CSA_C, "DD": DD_C, "DB": DB_C, "CV": CV_C, "FE": FE_C, "CDR": CDR_C,
    }
    return name, colors.get(name, NAVY)


# ══════════════════════════════════════════════════════════════
# 1. Title slide
# ══════════════════════════════════════════════════════════════
remove_existing_slides()

slide = add_slide(LAYOUT_TITLE)
if BIG_LOGO_PATH:
    logo_w = Emu(2500000)
    logo_h = Emu(int(2500000 * 366 / 960))
    slide.shapes.add_picture(BIG_LOGO_PATH, (SLIDE_W - logo_w) // 2, Emu(260000), width=logo_w, height=logo_h)
slide.shapes.title.text_frame.text = "Operational Complexity Meter"
for p in slide.shapes.title.text_frame.paragraphs:
    for r in p.runs:
        r.font.size = Pt(36)
        r.font.bold = True
        r.font.color.rgb = INK
subtitle_ph = slide.placeholders[1]
subtitle_ph.text_frame.text = (
    "Quantifying Operational Complexity in Kubernetes-Based Distributed Systems\n"
    "Bachelor's Thesis Defense — Department of Computer Science and Engineering\n\n"
    "Aabid Ali Sofi · Student ID 2023EBCS041\nAdvisor: Dr. Vasavi · 2026"
)
for i, p in enumerate(subtitle_ph.text_frame.paragraphs):
    for r in p.runs:
        r.font.size = Pt(16) if i == 0 else Pt(13)
        r.font.italic = i == 0
        r.font.color.rgb = INK2

# ══════════════════════════════════════════════════════════════
# 2. Agenda
# ══════════════════════════════════════════════════════════════
slide = content_slide("Agenda", 2)
col_w = (CONTENT_W - Emu(280000)) // 2
add_panel(slide, MARGIN, CONTENT_TOP, col_w, Emu(4300000), color=NAVY, body_lines=[
    "Problem, Motivation & Research Questions",
    "Related Work & the Research Gap",
    "System Goals & Architecture",
    "Metrics, Formulas & Composite Score",
    "Algorithms — SCC & Longest-Path DD",
    "Persistence, API & Deterministic Analytics",
], body_size=14)
add_panel(slide, MARGIN + col_w + Emu(280000), CONTENT_TOP, col_w, Emu(4300000), color=MAROON, body_lines=[
    "AI-Backed Insight Layer",
    "Dashboard Walkthrough",
    "Evaluation on online-store (9 services)",
    "Discussion, Limitations & Threats to Validity",
    "Comparison to Other Tools",
    "Conclusion & Future Work",
], body_size=14)

# ══════════════════════════════════════════════════════════════
# 3. Problem Statement & Motivation
# ══════════════════════════════════════════════════════════════
slide = content_slide("Problem Statement & Motivation", 3)
col_w = (CONTENT_W - Emu(280000)) // 2
left_x = MARGIN
right_x = MARGIN + col_w + Emu(280000)
add_panel(slide, left_x, CONTENT_TOP, col_w, Emu(1750000), title="What drives operational burden", color=FE_C, body_lines=[
    "Large, rapidly changing configuration surfaces",
    "Non-trivial dependency graphs (including cycles)",
    "Frequent configuration changes",
    "External exposure (Ingress, LB, host ports)",
    "Divergence between environments (drift)",
])
add_panel(slide, left_x, CONTENT_TOP + Emu(1850000), col_w, Emu(1000000), title="The gap", color=CV_C, body_lines=[
    ("Teams measure code complexity (cyclomatic, cognitive) but lack a lightweight, "
     "artifact-driven way to quantify operational complexity at the service level.", {"bullet": False}),
])
add_panel(slide, right_x, CONTENT_TOP, col_w, Emu(1650000), title="OCM helps teams", color=NAVY, body_lines=[
    ("Compare services and find complexity hotspots", {"bold": False}),
    ("Track complexity trends across time", {}),
    ("Explain complexity drivers with evidence", {}),
    ("Prioritize refactoring, standardization, guardrails", {}),
])
add_panel(slide, right_x, CONTENT_TOP + Emu(1750000), col_w, Emu(600000), color=INK2, body_lines=[
    ("ocm --repo ./k8s-repo --db ocm.sqlite --port 8080", {"bullet": False, "mono": True, "size": 11}),
])
add_callout(slide, MARGIN, Emu(4400000), CONTENT_W, Emu(500000),
            "Can operational complexity be approximated, explained, and ranked from static repository artifacts alone?",
            color=NAVY)

# ══════════════════════════════════════════════════════════════
# 4. Contributions & Research Questions
# ══════════════════════════════════════════════════════════════
slide = content_slide("Contributions & Research Questions", 4)
col_w = (CONTENT_W - Emu(280000)) // 2
add_panel(slide, MARGIN, CONTENT_TOP, col_w, Emu(4400000), title="Contributions", color=NAVY, body_lines=[
    "A concrete model operationalized as six service-level metrics",
    "Deterministic dependency analysis under cycles (SCC condensation + DAG longest-path)",
    "An end-to-end single-binary implementation (Go + embedded SQLite + dashboard)",
    "An evidence-first computation approach — every value is source-linked",
    "A deterministic, non-LLM analytical layer (ranking, cohort comparison, similarity, anomalies, narratives)",
], body_size=12.5)
rq_x = MARGIN + col_w + Emu(280000)
rq_rect = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, rq_x, CONTENT_TOP, col_w, Emu(4400000))
rq_rect.fill.solid(); rq_rect.fill.fore_color.rgb = PANEL
rq_rect.line.color.rgb = PBORDER; rq_rect.line.width = Pt(0.75); rq_rect.shadow.inherit = False
tf = rq_rect.text_frame
tf.word_wrap = True
tf.margin_left = Emu(150000); tf.margin_top = Emu(100000)
p = tf.paragraphs[0]
p.alignment = PP_ALIGN.LEFT
r = p.add_run(); r.text = "Research Questions"; r.font.bold = True; r.font.size = Pt(13); r.font.color.rgb = NAVY
for tag, color, text in [
    ("RQ1", DD_C, "Can operational complexity be approximated from static K8s YAML and Git history to produce stable, service-level measurements?"),
    ("RQ2", DB_C, "Can the approximation be made explainable — traceable to files, manifest kinds, and keys?"),
    ("RQ3", CDR_C, "Do metric breakdowns and composite scores provide actionable differentiation across a service cohort?"),
]:
    p = tf.add_paragraph(); p.space_before = Pt(10)
    r = p.add_run(); r.text = tag; r.font.bold = True; r.font.size = Pt(11); r.font.color.rgb = color
    p2 = tf.add_paragraph()
    r2 = p2.add_run(); r2.text = text; r2.font.size = Pt(11.5); r2.font.color.rgb = INK2

# ══════════════════════════════════════════════════════════════
# 5. Related Work & Research Gap
# ══════════════════════════════════════════════════════════════
slide = content_slide("Related Work & the Research Gap", 5)
headers = ["Tradition", "What it measures", "Layer"]
rows = [
    ["Code complexity (McCabe, Halstead)", "Difficulty of reading/testing source code", "Code"],
    ["Config-failure studies (Yin, Xu & Zhou)", "Config sprawl as a dominant cause of outages", "Config"],
    ["SRE / DORA (Accelerate)", "Delivery outcomes: lead time, change failure rate", "Process"],
    ["Graph-theoretic coupling (MacCormack, Tarjan)", "Change propagation via structural coupling", "Structure"],
    ["Repository mining (Nagappan & Ball, CodeScene)", "Churn as a defect / risk proxy", "History"],
    ["Cloud-native tooling (linters, scanners, GitOps)", "Policy compliance, not graded complexity", "Compliance"],
    [("OCM (this work)", True), ("Per-service, cohort-relative, evidence-backed score — offline", True), ("Gap", True)],
]
add_table(slide, MARGIN, CONTENT_TOP, CONTENT_W, Emu(3600000), headers, rows,
          col_widths=[1.5, 1.9, 0.7], header_size=11, body_size=10)
add_callout(slide, MARGIN, Emu(5450000), CONTENT_W, Emu(500000),
            "Existing metrics look at code; reliability metrics look at outcomes; cloud-native tools look at compliance. OCM occupies the gap between them.",
            color=MAROON, size=11)

# ══════════════════════════════════════════════════════════════
# 6. System Goals & Architecture
# ══════════════════════════════════════════════════════════════
slide = content_slide("System Goals & Architecture", 6)
left_w = int(CONTENT_W * 0.55)
right_w = CONTENT_W - left_w - Emu(280000)
right_x = MARGIN + left_w + Emu(280000)
diagram = [
    "┌─────────────────────────────────────┐",
    "│       ocm (single binary)            │",
    "│                                       │",
    "│  ┌──────┐  ┌────────┐  ┌────────┐   │",
    "│  │ CLI  │─▶│Pipeline│─▶│ SQLite │   │",
    "│  └──────┘  │        │  └────────┘   │",
    "│            │ Parser │      │        │",
    "│            │ GitLog │      ▼        │",
    "│            │ Metrics│  ┌────────┐   │",
    "│            │ Score  │  │HTTP API│   │",
    "│            └────────┘  │+Dashbd │   │",
    "│                        │  + AI  │   │",
    "│                        └────────┘   │",
    "└─────────────────────────────────────┘",
]
box = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, MARGIN, CONTENT_TOP, left_w, Emu(4300000))
box.fill.solid(); box.fill.fore_color.rgb = PANEL
box.line.color.rgb = PBORDER; box.line.width = Pt(0.75); box.shadow.inherit = False
tf = box.text_frame; tf.word_wrap = True; tf.margin_left = Emu(120000); tf.margin_top = Emu(150000)
for i, line in enumerate(diagram):
    p = tf.paragraphs[0] if i == 0 else tf.add_paragraph()
    p.alignment = PP_ALIGN.LEFT
    r = p.add_run(); r.text = line; r.font.name = "Consolas"; r.font.size = Pt(11.5); r.font.color.rgb = INK2

add_panel(slide, right_x, CONTENT_TOP, right_w, Emu(2050000), title="Goals", color=NAVY, body_lines=[
    "Repository-centric, no production access",
    "Service-level, comparable & trend-trackable",
    "Explainability via auditable evidence",
    "Deterministic on unchanged inputs",
], body_size=11.5)
add_panel(slide, right_x, CONTENT_TOP + Emu(2150000), right_w, Emu(950000), title="Non-Goals", color=CV_C, body_lines=[
    ("Incident prediction, live-cluster drift, automated remediation", {"bullet": False}),
], body_size=11.5)

# ══════════════════════════════════════════════════════════════
# 7. Data Model & Service Identification
# ══════════════════════════════════════════════════════════════
slide = content_slide("Data Model & Service Identification", 7)
col_w = (CONTENT_W - Emu(280000)) // 2
left_x = MARGIN; right_x = MARGIN + col_w + Emu(280000)
add_panel(slide, left_x, CONTENT_TOP, col_w, Emu(1750000), title="Service Identity — 2 Strategies", color=NAVY, body_lines=[
    "dir (default) — first directory segment under --repo",
    "manifest — best-effort from metadata.name",
    ("Affects any metric needing file→service mapping (notably CV and CDR).", {"bullet": False, "size": 10, "color": INK3}),
], body_size=12)
add_panel(slide, left_x, CONTENT_TOP + Emu(1850000), col_w, Emu(2450000), title="Reproducibility", color=DD_C, body_lines=[
    "Identity strategy: --service-key",
    "CV lookback: --cv-window <days>",
    "Repository revision (commit hash)",
    ("Goal: identical values on unchanged inputs, modulo runAt and the CV window boundary.", {"bullet": False, "size": 10, "color": INK3}),
], body_size=11.5)
add_panel(slide, right_x, CONTENT_TOP, col_w, Emu(3250000), title="Evidence Traceability", color=CDR_C, body_lines=[
    ("Every evidence item stores:", {"bullet": False}),
    "Component label (env, resource, ingress_endpoint, commit, env_override, …)",
    "Key/value (env var name, dependency, commit hash)",
    "Manifest context (kind/name) + source path",
], body_size=12)
add_callout(slide, right_x, CONTENT_TOP + Emu(3350000), col_w, Emu(850000),
            "Evidence powers dashboard drill-down and debugging of metric validity.", color=CDR_C, size=10.5)

# ══════════════════════════════════════════════════════════════
# 8. The 6 Metrics
# ══════════════════════════════════════════════════════════════
slide = content_slide("The 6 Metrics", 8)
headers = ["Metric", "What It Measures", "How"]
rows = [
    ["CSA", "Configuration Surface Area", "Env vars, ports, resources, replicas, spec keys"],
    ["DD", "Dependency Depth", "Longest path in SCC-condensed dependency DAG"],
    ["DB", "Dependency Breadth", "Direct upstream + downstream dependency count"],
    ["CV", "Change Volatility", "Git commits affecting config in lookback window"],
    ["FE", "Failure Exposure", "Exposed endpoints (LB, NodePort, Ingress, hostPort, ext URLs)"],
    ["CDR", "Config Drift Risk", "Env-specific overrides (dev/staging/prod overlays)"],
]
add_table(slide, MARGIN, CONTENT_TOP, CONTENT_W, Emu(3050000), headers, rows,
          col_widths=[0.7, 1.8, 2.2], header_size=12, body_size=11.5)
col_w = (CONTENT_W - Emu(280000)) // 2
add_panel(slide, MARGIN, Emu(4950000), col_w, Emu(750000), title="Normalization (Min-Max, per run)", color=DB_C,
          body_lines=[("norm(v) = (v − min) / (max − min)", {"bullet": False, "mono": True, "size": 12})])
add_panel(slide, MARGIN + col_w + Emu(280000), Emu(4950000), col_w, Emu(750000), title="Composite OCM Score", color=NAVY,
          body_lines=[("OCM = Σ w_m · norm_m   (w_m = 1/6 default)", {"bullet": False, "mono": True, "size": 12})])

# ══════════════════════════════════════════════════════════════
# 9. Metric Formulas
# ══════════════════════════════════════════════════════════════
slide = content_slide("Metric Formulas", 9)
formulas = [
    ("CSA", CSA_C, "CSA(s) = |env| + |ports| + |resources| + |replicas| + |spec keys|"),
    ("DD", DD_C, "DD(s) = max over paths p in SCC-DAG of |p|"),
    ("DB", DB_C, "DB(s) = deg⁺(s) + deg⁻(s)"),
    ("CV", CV_C, "CV(s) = |{ c : touches(c, s) and c in [t − Δ, t] }|"),
    ("FE", FE_C, "FE(s) = |LB| + |NP| + |Ingress| + |hostPorts| + |ext URLs|"),
    ("CDR", CDR_C, "CDR(s) = Σ_f (|envs(f)| − 1)⁺"),
]
col_w = (CONTENT_W - Emu(200000)) // 2
row_h = Emu(1220000)
for i, (label, color, formula) in enumerate(formulas):
    col = i % 2
    row = i // 2
    x = MARGIN + col * (col_w + Emu(200000))
    y = CONTENT_TOP + row * (row_h + Emu(100000))
    rect = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, x, y, col_w, row_h)
    rect.fill.solid(); rect.fill.fore_color.rgb = PANEL
    rect.line.color.rgb = PBORDER; rect.line.width = Pt(0.75); rect.shadow.inherit = False
    tf = rect.text_frame; tf.word_wrap = True
    tf.margin_left = Emu(150000); tf.margin_top = Emu(100000)
    p = tf.paragraphs[0]
    p.alignment = PP_ALIGN.LEFT
    r = p.add_run(); r.text = label; r.font.bold = True; r.font.size = Pt(13); r.font.color.rgb = color
    p2 = tf.add_paragraph()
    p2.alignment = PP_ALIGN.LEFT
    r2 = p2.add_run(); r2.text = formula; r2.font.size = Pt(11); r2.font.color.rgb = INK
add_callout(slide, MARGIN, Emu(5800000), CONTENT_W, Emu(430000),
            "Missing metrics are treated as normalized 0 — deterministic, but visible via warnings and evidence gaps.",
            color=CV_C, size=10.5)

# ══════════════════════════════════════════════════════════════
# 10. Implementation Footprint
# ══════════════════════════════════════════════════════════════
slide = content_slide("Implementation Footprint", 10)
items = [
    ("2 Dependencies Only", NAVY, "yaml.v3 + modernc.org/sqlite (pure Go, no CGO)"),
    ("Modular Packages", CDR_C, "model, parser, pipeline, gitlog, storage, api, ai, dashboard"),
    ("Embedded Everything", DD_C, "go:embed dashboard assets — single cross-compilable binary"),
    ("AI is Optional & Off by Default", CV_C, "--ai=off|openrouter — deterministic engine works standalone"),
]
col_w = (CONTENT_W - Emu(280000)) // 2
row_h = Emu(2000000)
for i, (title, color, body) in enumerate(items):
    col = i % 2
    row = i // 2
    x = MARGIN + col * (col_w + Emu(280000))
    y = CONTENT_TOP + row * (row_h + Emu(200000))
    add_panel(slide, x, y, col_w, row_h, title=title, color=color,
              body_lines=[(body, {"bullet": False})], body_size=12, title_size=13)

# ══════════════════════════════════════════════════════════════
# 11. Graph Algorithms — Dependency Depth
# ══════════════════════════════════════════════════════════════
slide = content_slide("Graph Algorithms — Dependency Depth", 11)
col_w = (CONTENT_W - Emu(280000)) // 2
left_x = MARGIN; right_x = MARGIN + col_w + Emu(280000)
add_panel(slide, left_x, CONTENT_TOP, col_w, Emu(950000), title="Problem", color=FE_C, body_lines=[
    ("Dependency graphs may have cycles (A → B → A), so a plain \"longest path\" is ill-defined (NP-hard in general).", {"bullet": False}),
], body_size=11.5)
add_panel(slide, left_x, CONTENT_TOP + Emu(1050000), col_w, Emu(1900000), title="Solution — SCC Condensation", color=CDR_C, body_lines=[
    "Tarjan's algorithm finds SCCs — O(V+E)",
    "Condense each SCC to a single node → DAG",
    "Longest path on a DAG via DFS + memoization",
    "dp[x] = 1 + max(dp[y]) over edges x → y",
], body_size=11.5)
add_panel(slide, right_x, CONTENT_TOP, col_w, Emu(1900000), title="Why not shortest paths / Floyd–Warshall?", color=DD_C, body_lines=[
    "DD is a worst-case proxy — deepest chain a failure or change can propagate through, not a hop-count minimum",
    "A single shortcut edge would collapse a shortest-path result even though deep chains still exist operationally",
    "Edges are inferred / unweighted — APSP implies a distance semantics not justified here",
], body_size=11)
mono_box = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, right_x, CONTENT_TOP + Emu(2000000), col_w, Emu(1350000))
mono_box.fill.solid(); mono_box.fill.fore_color.rgb = PANEL
mono_box.line.color.rgb = PBORDER; mono_box.line.width = Pt(0.75); mono_box.shadow.inherit = False
tf = mono_box.text_frame; tf.word_wrap = True; tf.margin_left = Emu(120000); tf.margin_top = Emu(100000)
lines = [
    "A → B → C    (B ↔ A = cycle)",
    "    ↑ ↙",
    "    A",
    "",
    "SCC: {A, B} → node S1",
    "DAG: S1 → C",
    "DD[A] = DD[B] = 1,  DD[C] = 0",
]
for i, line in enumerate(lines):
    p = tf.paragraphs[0] if i == 0 else tf.add_paragraph()
    p.alignment = PP_ALIGN.LEFT
    r = p.add_run(); r.text = line; r.font.name = "Consolas"; r.font.size = Pt(10.5); r.font.color.rgb = INK2

# ══════════════════════════════════════════════════════════════
# 12. Persistence & REST API
# ══════════════════════════════════════════════════════════════
slide = content_slide("Persistence & REST API", 12)
col_w = (CONTENT_W - Emu(280000)) // 2
left_x = MARGIN; right_x = MARGIN + col_w + Emu(280000)
sql_box = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, left_x, CONTENT_TOP, col_w, Emu(2650000))
sql_box.fill.solid(); sql_box.fill.fore_color.rgb = PANEL
sql_box.line.color.rgb = PBORDER; sql_box.line.width = Pt(0.75); sql_box.shadow.inherit = False
tf = sql_box.text_frame; tf.word_wrap = True; tf.margin_left = Emu(140000); tf.margin_top = Emu(100000)
p = tf.paragraphs[0]
p.alignment = PP_ALIGN.LEFT
r = p.add_run(); r.text = "SQLite Time Series — 4 Tables"; r.font.bold = True; r.font.size = Pt(12); r.font.color.rgb = NAVY
sql_lines = [
    "services(id, name, repository)",
    "metrics(id, service_id, metric_type,",
    "        metric_value, timestamp)",
    "composite_scores(id, service_id,",
    "        ocm_score, timestamp)",
    "metric_evidence(id, service_id,",
    "        metric_type, component,",
    "        evidence_key, evidence_value,",
    "        source_path, manifest_kind,",
    "        manifest_name, timestamp)",
]
for line in sql_lines:
    p = tf.add_paragraph()
    r = p.add_run(); r.text = line; r.font.name = "Consolas"; r.font.size = Pt(10); r.font.color.rgb = INK2
add_panel(slide, right_x, CONTENT_TOP, col_w, Emu(2650000), title="GET /overview — a Feature-Report Endpoint", color=DD_C, body_lines=[
    "percentiles — cohort rank per metric & OCM",
    "outliers — robust MAD-based z-score flags",
    "similarServices — nearest neighbor in 6-D metric space",
    "biggestMovers — largest run-to-run score deltas",
    "trendAlerts — divergence from own recent history",
    "ruleSummaries — deterministic narrative summaries",
], body_size=11)
json_box = slide.shapes.add_shape(MSO_SHAPE.RECTANGLE, MARGIN, CONTENT_TOP + Emu(2750000), CONTENT_W, Emu(1500000))
json_box.fill.solid(); json_box.fill.fore_color.rgb = PANEL
json_box.line.color.rgb = PBORDER; json_box.line.width = Pt(0.75); json_box.shadow.inherit = False
tf = json_box.text_frame; tf.word_wrap = True; tf.margin_left = Emu(140000); tf.margin_top = Emu(100000)
json_lines = [
    '{"service": "api", "ocm": 0.679,',
    ' "percentiles": {"CSA": 100, "DB": 100, "FE": 88, "OCM": 100},',
    ' "outliers": [{"metric": "DB", "direction": "high", "z": 4.047}],',
    ' "similarServices": [{"name": "web", "distance": 0.446}]}',
]
for i, line in enumerate(json_lines):
    p = tf.paragraphs[0] if i == 0 else tf.add_paragraph()
    p.alignment = PP_ALIGN.LEFT
    r = p.add_run(); r.text = line; r.font.name = "Consolas"; r.font.size = Pt(10.5); r.font.color.rgb = INK2

# ══════════════════════════════════════════════════════════════
# 13. Deterministic, Non-LLM Analytical Layer
# ══════════════════════════════════════════════════════════════
slide = content_slide("Deterministic, Non-LLM Analytical Layer", 13)
add_textbox(slide, MARGIN, CONTENT_TOP, CONTENT_W, Emu(450000), [
    ("\"AI-like\" usefulness without an AI: standard data-analysis techniques over the latest cohort and stored time series.", {"size": 12.5, "color": INK2}),
])
headers = ["Feature", "Technique → Value"]
rows = [
    ["Percentiles", "Cohort rank (0–100) per metric and OCM → \"how does this service compare?\""],
    ["Outlier flags", "Median/MAD robust z-score → high-confidence anomaly detection, not noisy alerts"],
    ["Similarity", "Nearest neighbor in normalized 6-D metric space → find comparable services"],
    ["Biggest movers", "Largest absolute run-to-run composite delta → surfaces regressions"],
    ["Trend alerts", "Latest OCM vs. own recent history → self-relative drift detection"],
    ["Rule summaries", "Top weighted contributors → fixed narrative templates → compact analyst note"],
]
add_table(slide, MARGIN, CONTENT_TOP + Emu(500000), CONTENT_W, Emu(3000000), headers, rows,
          col_widths=[1.1, 2.4], header_size=11.5, body_size=11)
add_callout(slide, MARGIN, Emu(5450000), CONTENT_W, Emu(500000),
            "Deterministic and reproducible — a useful midpoint between raw numbers and full LLM generation.",
            color=GOOD, size=11.5)

# ══════════════════════════════════════════════════════════════
# 14. AI-Backed Insight Layer
# ══════════════════════════════════════════════════════════════
slide = content_slide("AI-Backed Insight Layer", 14)
col_w = (CONTENT_W - Emu(280000)) // 2
left_x = MARGIN; right_x = MARGIN + col_w + Emu(280000)
add_panel(slide, left_x, CONTENT_TOP, col_w, Emu(1350000), title="Two On-Demand, Cached Insight Kinds", color=NAVY, body_lines=[
    "Explanation — why is this service complex?",
    "Recommendation — what should I do about it?",
    ("Cache key: (service, run, kind, model, promptVersion, inputHash)", {"bullet": False, "size": 9, "color": INK3}),
], body_size=10.5)
add_panel(slide, left_x, CONTENT_TOP + Emu(1450000), col_w, Emu(1050000), title="The model never sees manifests", color=CDR_C, body_lines=[
    ("Input is a small redacted JSON: raw + normalized metrics, per-metric contribution and percentile, the composite score, and a handful of redacted evidence strings.", {"bullet": False}),
], body_size=10.5)
add_panel(slide, left_x, CONTENT_TOP + Emu(2600000), col_w, Emu(1250000), title="Numbers are never trusted from the model", color=NAVY, body_lines=[
    ("A server-side step overwrites every driver's normalized value, contribution, and percentile with authoritative engine values, then validates and clamps ranges.", {"bullet": False}),
], body_size=10.5)
add_panel(slide, right_x, CONTENT_TOP, col_w, Emu(1150000), title="Remediation — playbook-guided, not vacuous", color=DD_C, body_lines=[
    ("A naive prompt just inverts each metric. OCM embeds a per-metric remediation playbook (ConfigMaps, Ingress+TLS, circuit breakers, Kustomize overlays…) so advice is concrete and evidence-grounded.", {"bullet": False}),
], body_size=10)
add_panel(slide, right_x, CONTENT_TOP + Emu(1250000), col_w, Emu(1350000), title="Provider Routing — OpenRouter", color=CV_C, body_lines=[
    "--ai=off|openrouter (default off)",
    "--ai-model <id> — any catalogue model, forwarded verbatim",
    "Default: meta-llama/llama-3.3-70b-instruct",
    "response_format: json_object, temperature: 0.2",
], body_size=10)
add_panel(slide, right_x, CONTENT_TOP + Emu(2700000), col_w, Emu(1150000), color=INK2, body_lines=[
    ("Why mid-size, not frontier? The task is bounded, fact-supplied generation (JSON→JSON), not open-ended reasoning. Model choice becomes a cost/quality knob, not a correctness-critical component.", {"bullet": False}),
], body_size=9.5)

# ══════════════════════════════════════════════════════════════
# 15. Dashboard — Design & Overview
# ══════════════════════════════════════════════════════════════
slide = content_slide("Dashboard — Design & Overview", 15)
left_w = int(CONTENT_W * 0.38)
right_w = CONTENT_W - left_w - Emu(250000)
right_x = MARGIN + left_w + Emu(250000)
add_panel(slide, MARGIN, CONTENT_TOP, left_w, Emu(2050000), title="Views & Charts", color=NAVY, body_lines=[
    "Composite OCM score hero card",
    "6 metric tiles with color coding",
    "OCM trend chart (Canvas)",
    "Radar chart + bar chart",
    "Service comparison table",
    "Evidence drill-down modal",
], body_size=11)
add_panel(slide, MARGIN, CONTENT_TOP + Emu(2150000), left_w, Emu(1150000), title="Tech Stack", color=CDR_C, body_lines=[
    "Pure HTML/CSS/JS (no frameworks)",
    "Canvas-based chart rendering",
    "Embedded via go:embed — zero external files",
], body_size=11)
add_picture_fit(slide, "docs/screenshots/dashboard-overview.png", right_x, CONTENT_TOP, right_w, Emu(3900000),
                caption="Repository overview — composite score, 9 services, 6 metric tiles")

# ══════════════════════════════════════════════════════════════
# 16. Dashboard — Service Detail & Evidence
# ══════════════════════════════════════════════════════════════
slide = content_slide("Dashboard — Service Detail & Evidence", 16)
col_w = (CONTENT_W - Emu(250000)) // 2
add_picture_fit(slide, "docs/screenshots/dashboard-service.png", MARGIN, CONTENT_TOP, col_w, Emu(4000000),
                caption="Service detail view — normalized profile & raw metrics")
add_picture_fit(slide, "docs/screenshots/dashboard-evidence.png", MARGIN + col_w + Emu(250000), CONTENT_TOP, col_w, Emu(4000000),
                caption="Evidence drill-down — source-linked, auditable")

# ══════════════════════════════════════════════════════════════
# 17. Evaluation — Dataset & Service Ranking
# ══════════════════════════════════════════════════════════════
slide = content_slide("Evaluation — Dataset & Service Ranking", 17)
add_textbox(slide, MARGIN, CONTENT_TOP, CONTENT_W, Emu(400000), [
    ("Run against testdata/online-store — 9 services, --service-key dir, --cv-window 30.", {"size": 12, "color": INK2}),
])
headers = ["Service", "OCM", "CSA", "DD", "DB", "FE", "CDR", "Pctile"]
rows = [
    [("api", True), ("0.679", True), "25", "2", "11", "4", "2", "p100"],
    ["gateway", "0.641", "23", "4", "4", "7", "2", "p88"],
    ["web", "0.380", "18", "3", "6", "2", "1", "p75"],
    ["catalog", "0.300", "21", "1", "8", "2", "0", "p63"],
    ["worker", "0.259", "15", "3", "5", "3", "0", "p50"],
    ["db", "0.195", "17", "0", "5", "1", "1", "p38"],
    ["payment", "0.182", "16", "2", "5", "1", "0", "p25"],
    ["cart", "0.093", "16", "1", "4", "0", "0", "p13"],
    ["cache", "0.024", "12", "0", "5", "0", "0", "p0"],
]
align_cols = [PP_ALIGN.LEFT] + [PP_ALIGN.CENTER] * 7
add_table(slide, MARGIN, CONTENT_TOP + Emu(400000), CONTENT_W, Emu(3950000), headers, rows,
          col_widths=[1.3, 0.75, 0.65, 0.65, 0.65, 0.65, 0.75, 0.75], header_size=11, body_size=10.5, align_cols=align_cols)
add_callout(slide, MARGIN, Emu(5900000), CONTENT_W, Emu(380000),
            "api ranks highest via combined CSA + DB + FE, not one feature — the ranking is interpretable, not opaque.",
            color=MAROON, size=10.5)

# ══════════════════════════════════════════════════════════════
# 18. Evaluation — Analytical Visualizations
# ══════════════════════════════════════════════════════════════
slide = content_slide("Evaluation — Analytical Visualizations", 18)
imgs = [
    ("docs/charts/repo-metric-averages.png", "Repo-average metrics — CSA dominates; CV flat (fixture predates 30-day window)"),
    ("docs/charts/ocm-ranking.png", "OCM ranking — clear separation between api/gateway and the rest"),
    ("docs/charts/normalized-metric-heatmap.png", "Normalized heatmap — the cohort feature space for scoring & similarity"),
    ("docs/charts/top5-percentile-profiles.png", "Top-5 percentile profiles — api/gateway peak on different dimensions"),
]
col_w = (CONTENT_W - Emu(220000)) // 2
row_h = Emu(2150000)
for i, (path, caption) in enumerate(imgs):
    col = i % 2
    row = i // 2
    x = MARGIN + col * (col_w + Emu(220000))
    y = CONTENT_TOP + row * (row_h + Emu(280000))
    add_picture_fit(slide, path, x, y, col_w, Emu(1750000), caption=caption)

# ══════════════════════════════════════════════════════════════
# 19. Evaluation — Feature-wise Results for api
# ══════════════════════════════════════════════════════════════
slide = content_slide("Evaluation — Feature-wise Results for api", 19)
headers = ["Analytical Output", "Observed Result"]
rows = [
    ["Composite score", "0.679 — highest in cohort"],
    ["Percentile summary", "CSA p100, DB p100, FE p88, OCM p100"],
    ["Outlier flag", "DB flagged high, robust z = 4.047"],
    ["Nearest neighbor", "web, distance 0.446 — differs most on DB & CSA"],
    ["Rule summary", "Primary drivers: CSA, DB — CDR also elevated"],
    ["Evidence volume", "25 CSA evidence items in the latest run"],
]
add_table(slide, MARGIN, CONTENT_TOP, CONTENT_W, Emu(2900000), headers, rows,
          col_widths=[1.5, 2.4], header_size=12, body_size=11.5)
col_w = (CONTENT_W - Emu(220000)) // 2
add_panel(slide, MARGIN, Emu(4750000), col_w, Emu(900000), body_lines=[
    ("Only one strong cohort outlier flagged across 9 services × 6 metrics — selective, not noisy.", {"bullet": False}),
], body_size=11)
add_panel(slide, MARGIN + col_w + Emu(220000), Emu(4750000), col_w, Emu(900000), body_lines=[
    ("biggestMovers/trendAlerts are empty — correctly, since only one run exists (not a defect).", {"bullet": False}),
], body_size=11)

# ══════════════════════════════════════════════════════════════
# 20. Testing & Validation
# ══════════════════════════════════════════════════════════════
slide = content_slide("Testing & Validation", 20)
col_w = (CONTENT_W - Emu(400000)) // 3
groups = [
    ("Parser (16) + Pipeline (8)", NAVY, [
        "FE detection, dependency extraction",
        "DD cycle handling (Tarjan's), DB degree counting",
        "Normalization edge cases",
    ]),
    ("GitLog (6) + Storage (3)", DD_C, [
        "git log parsing, empty-output handling",
        "Round-trip persistence of all metric types",
    ]),
    ("API (6) + AI (5)", CDR_C, [
        "/overview analytics fields",
        "AI output-contract validation & clamping",
    ]),
]
for i, (title, color, body) in enumerate(groups):
    x = MARGIN + i * (col_w + Emu(200000))
    add_panel(slide, x, CONTENT_TOP, col_w, Emu(2100000), title=title, color=color, body_lines=body, body_size=11, title_size=11.5)
add_callout(slide, MARGIN, CONTENT_TOP + Emu(2300000), CONTENT_W, Emu(500000),
            "44 automated tests across 6 packages   ·   Build clean   ·   Deterministic on unchanged inputs",
            color=GOOD, size=12)

# ══════════════════════════════════════════════════════════════
# 21. Discussion: Tradeoffs, Limitations & Threats to Validity
# ══════════════════════════════════════════════════════════════
slide = content_slide("Discussion: Tradeoffs, Limitations & Threats to Validity", 21)
col_w = (CONTENT_W - Emu(400000)) // 3
groups = [
    ("Key Tradeoffs", NAVY, [
        "Heuristics vs. completeness",
        "Cohort-relative vs. cross-repo comparability",
        "Equal weights (no labeled ground truth)",
        "Single-binary vs. heavy processing",
    ]),
    ("Limitations", CV_C, [
        "No Helm template rendering",
        "Naming/pattern-based dependency inference",
        "CV needs Git; FE misses gateway-mediated exposure",
        "CDR depends on naming conventions",
    ]),
    ("Threats to Validity", FE_C, [
        "Construct: metrics are proxies, not ground truth",
        "External: repo conventions vary widely",
        "Measurement: heuristics can under/overcount",
    ]),
]
for i, (title, color, body) in enumerate(groups):
    x = MARGIN + i * (col_w + Emu(200000))
    add_panel(slide, x, CONTENT_TOP, col_w, Emu(2650000), title=title, color=color, body_lines=body, body_size=11, title_size=11.5)
add_callout(slide, MARGIN, CONTENT_TOP + Emu(2850000), CONTENT_W, Emu(500000),
            "Evidence traceability mitigates these risks — every computation is auditable back to source.",
            color=MAROON, size=12)

# ══════════════════════════════════════════════════════════════
# 22. Comparison to Other Tools
# ══════════════════════════════════════════════════════════════
slide = content_slide("Comparison to Other Tools", 22)
headers = ["Category (examples)", "Output", "Graded", "Cohort-rel.", "Offline"]
rows = [
    ["Schema validators (kubeconform)", "Valid / invalid", "No", "No", "Yes"],
    ["Best-practice linters (kube-score, Polaris)", "Pass/fail, % compliant", "No", "No", "Yes"],
    ["Policy / security scanners (OPA, Checkov, Trivy)", "Violations, CVEs", "No", "No", "Partial"],
    ["Service catalogs / scorecards (Backstage, Cortex)", "Maturity level / rubric", "Partial", "No", "Partial"],
    ["GitOps / drift (Argo CD, Flux, driftctl)", "Sync / drift status", "No", "No", "No"],
    ["Code-complexity (SonarQube, CodeScene)", "Complexity, hotspots", "Yes (code)", "No", "Yes"],
    ["Delivery / DORA (Sleuth, LinearB)", "Process metrics", "No", "Partial", "No"],
    [("OCM (this work)", True), ("Per-service complexity score", True), ("Yes", True), ("Yes", True), ("Yes", True)],
]
align_cols = [PP_ALIGN.LEFT, PP_ALIGN.LEFT, PP_ALIGN.CENTER, PP_ALIGN.CENTER, PP_ALIGN.CENTER]
add_table(slide, MARGIN, CONTENT_TOP, CONTENT_W, Emu(3900000), headers, rows,
          col_widths=[1.7, 1.5, 0.85, 0.85, 0.75], header_size=10.5, body_size=10, align_cols=align_cols)
add_callout(slide, MARGIN, Emu(5750000), CONTENT_W, Emu(450000),
            "No existing tool computes a normalized, cohort-relative, evidence-backed operational-complexity score from static manifests + Git history alone.",
            color=NAVY, size=10.5)

# ══════════════════════════════════════════════════════════════
# 23. Conclusion & Future Work
# ══════════════════════════════════════════════════════════════
slide = content_slide("Conclusion & Future Work", 23)
col_w = (CONTENT_W - Emu(280000)) // 2
left_x = MARGIN; right_x = MARGIN + col_w + Emu(280000)
add_panel(slide, left_x, CONTENT_TOP, col_w, Emu(4300000), title="What OCM Demonstrates", color=GOOD, body_lines=[
    "A repository-centric, evidence-backed engine approximates multiple dimensions of operational complexity (RQ1)",
    "Every value is source-traceable to files, keys, and manifests (RQ2)",
    "Rankings, percentiles & narratives give actionable differentiation (RQ3)",
    "Deterministic engine + optional, contract-validated AI layer coexist safely",
], body_size=12)
add_panel(slide, right_x, CONTENT_TOP, col_w, Emu(4300000), title="Future Work", color=NAVY, body_lines=[
    "Helm-native analysis (render via Helm SDK)",
    "Better dependency extraction (Service selectors, Ingress backends, DNS)",
    "Weight calibration using incident/toil datasets",
    "Cross-repo calibration via reference cohorts",
    "Incremental re-analysis for very large repositories",
], body_size=12)

# ══════════════════════════════════════════════════════════════
# 24. Thank You
# ══════════════════════════════════════════════════════════════
slide = add_slide(LAYOUT_SECTION)
add_brand_chrome(slide, include_separator=False)
slide.shapes.title.text_frame.text = "Thank You"
for p in slide.shapes.title.text_frame.paragraphs:
    for r in p.runs:
        r.font.size = Pt(40)
        r.font.bold = True
        r.font.color.rgb = INK
        r.font.italic = False
text_ph = slide.placeholders[1]
text_ph.text_frame.text = (
    "Questions?\n\n"
    "Aabid Ali Sofi · Student ID 2023EBCS041\n"
    "Operational Complexity Meter — Bachelor's Thesis\n\n"
    "github.com/aabidsofi19/ocm"
)
for i, p in enumerate(text_ph.text_frame.paragraphs):
    for r in p.runs:
        r.font.size = Pt(16) if i == 0 else Pt(13)
        r.font.italic = i == 0
        r.font.color.rgb = NAVY if "github.com" in r.text else INK2

prs.save(OUT)
print("Saved", OUT, "with", len(prs.slides.__iter__.__self__._sldIdLst), "slides")
print("Slide count:", len(prs.slides._sldIdLst))
