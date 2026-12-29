<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:import href="PATH_TO_FILE/items/common.xsl"/>
<xsl:output method="html" encoding="utf-8" indent="yes"/>
<xsl:key name="byType" match="Operation" use="@type"/>
<xsl:template match="Root">
<html><head><title>Отчёт</title><xsl:call-template name="style"/></head>
<body>
<div class="header"><xsl:call-template name="logo"/><span class="num">№ <xsl:value-of select="@number"/></span></div>
<h1>Сводный отчёт</h1>
<table class="info"><tbody>
<xsl:for-each select="Client/*"><tr><td class="k"><xsl:value-of select="@title"/></td><td><xsl:value-of select="."/></td></tr></xsl:for-each>
</tbody></table>
<h2>Итоги по видам</h2>
<table class="bordered"><thead><tr><th>Вид</th><th>Количество</th><th>Сумма</th></tr></thead><tbody>
<xsl:for-each select="Operations/Operation[generate-id()=generate-id(key('byType',@type)[1])]"><xsl:sort select="@type"/>
<tr><td><xsl:value-of select="@type"/></td><td class="r"><xsl:value-of select="count(key('byType',@type))"/></td>
<td class="r"><xsl:value-of select="format-number(sum(key('byType',@type)/@amount),'#,##0.00')"/></td></tr></xsl:for-each>
</tbody></table>
<h2>Операции</h2>
<table class="bordered paged"><thead><tr><th>№</th><th>Дата</th><th>Вид</th><th>Описание</th><th>Сумма</th></tr></thead><tbody>
<xsl:for-each select="Operations/Operation"><tr><xsl:if test="position() mod 2 = 0"><xsl:attribute name="class">even</xsl:attribute></xsl:if>
<td class="r"><xsl:value-of select="position()"/></td><td><xsl:call-template name="date"><xsl:with-param name="d" select="@date"/></xsl:call-template></td>
<td><xsl:value-of select="@type"/></td><td><xsl:value-of select="."/></td><td class="r"><xsl:value-of select="format-number(@amount,'#,##0.00')"/></td></tr></xsl:for-each>
</tbody></table>
<xsl:apply-templates select="Notes/Note"/>
</body></html>
</xsl:template>
<xsl:template match="Note"><div class="note"><b><xsl:value-of select="@title"/>.</b><xsl:text> </xsl:text><xsl:value-of select="."/></div></xsl:template>
</xsl:stylesheet>
