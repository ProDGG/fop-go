<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:template name="style"><style>
@page { size: A4 landscape; margin: 60pt 30pt 40pt 30pt; @top-left { content: element(header); } @bottom-right { content: "Страница " counter(page) " из " counter(pages); font-family: Arial; font-size: 8pt; } }
body { font-family: Arial; font-size: 9pt; margin: 0 }
.header { position: running(header); font-family: Arial; font-size: 8pt }
.num { padding-left: 20px; color: #4F81BD }
h1 { font-size: 16pt; color: #4F81BD } h2 { font-size: 1.3em; border-bottom: 1px solid #4F81BD; page-break-after: avoid }
table { width: 100%; border-collapse: collapse } td, th { padding: 4px; text-align: left; vertical-align: top }
.info .k { width: 30%; color: #666666 } .bordered td, .bordered th { border: 1px solid #888888 }
th { background-color: #DCE6F1 } .r { text-align: right } tr.even td { background-color: #F5F5F5 } tr { page-break-inside: avoid }
.paged { -fs-table-paginate: paginate }
.note { margin-top: 10px; padding: 6px; border-left: 3px solid #EB1E23; text-align: justify; page-break-inside: avoid }
</style></xsl:template>
<xsl:template name="logo"><img style="width: 60px; height: auto" src="data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSI2MCIgaGVpZ2h0PSIyMCIgdmlld0JveD0iMCAwIDYwIDIwIj48cmVjdCB3aWR0aD0iMTgiIGhlaWdodD0iMTgiIGZpbGw9IiMyREFBRTEiLz48Y2lyY2xlIGN4PSIzNSIgY3k9IjkiIHI9IjgiIGZpbGw9IiNFQjFFMjMiLz48L3N2Zz4="/></xsl:template>
<xsl:template name="date"><xsl:param name="d"/><xsl:value-of select="concat(substring($d,9,2),'.',substring($d,6,2),'.',substring($d,1,4))"/></xsl:template>
</xsl:stylesheet>
