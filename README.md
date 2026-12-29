# Тестовые данные fop-go

Эта ветка хранит эталоны, снятые с настоящих Java-движков. Здесь только **синтетические** данные: случайные
документы и выдуманный отчёт. Реальные отчёты сюда класть нельзя, репозиторий публичный.

| Каталог | Что внутри | Эталон |
|---|---|---|
| `html/` | случайные HTML/CSS-документы (`*.html`) и координаты всех текстов и фигур (`*.golden`) | Flying Saucer 9.1.22 + iText 5.5.12 |
| `report/` | целый отчёт: XML, шаблоны XSLT и `report.ref.pdf` | `java-service` |
| `fo/` | PDF для файлов `testdata/fidelity/*.fo` основной ветки | Apache FOP 2.11 |

## Проверка (Java не нужна)

```sh
git clone https://github.com/ProDGG/fop-go
git clone -b testdata --single-branch https://github.com/ProDGG/fop-go fop-go-testdata
fop-go-testdata/check.sh fop-go
```

## Как пополнить

```sh
cd fop-go
(cd java-service && mvn -B package)
# ещё 500 случайных документов с эталонами (seed: любое не занятое число)
go run ./tools/fsdiff -corpus ../fop-go-testdata/html -n 500 -seed 200000
# свой документ: положите name.html и снимите эталон
go run ./tools/fsdiff -golden ../fop-go-testdata/html/name.html
```

`report.ref.pdf` получен запросом к `java-service` со шрифтами Liberation в `FONTS_DIR` (см. `java-service/README.md`),
файлы `fo/` получены командой `go run ./tools/fidelity`.
