// Writes src/fonts.css from the @fontsource packages: only the scripts worth
// shipping. Run it from web/ after updating those packages: node scripts/fonts.mjs
import { readFileSync, writeFileSync } from "node:fs";

function faces(pkg, family, subsets) {
	const css = readFileSync(`node_modules/${pkg}/wght.css`, "utf8");
	const slug = pkg.split("/")[1];
	return subsets
		.map((subset) => {
			const file = `files/${slug}-${subset}-wght-normal.woff2`;
			const face = css.split("@font-face").find((f) => f.includes(file));
			const range = face.match(/unicode-range: ([^;]+);/)[1];
			return (
				`/* ${subset} */\n@font-face {\n\tfont-family: "${family}";\n\tfont-style: normal;\n\tfont-display: swap;\n` +
				`\tfont-weight: 100 800;\n\tsrc: url("../node_modules/${pkg}/${file}") format("woff2");\n\tunicode-range: ${range};\n}\n`
			);
		})
		.join("\n");
}

writeFileSync(
	"src/fonts.css",
	`/* Written by scripts/fonts.mjs from the @fontsource packages (SIL Open Font
   License). A file is fetched only when the page shows a character in its
   range. Every range holds the space, and the last face that has a character
   wins: Latin must stay last, or a space would fetch another script's file. */\n\n` +
		faces("@fontsource-variable/playpen-sans", "Playpen Sans", ["cyrillic", "cyrillic-ext", "greek", "vietnamese", "latin-ext", "latin"]) +
		"\n" +
		faces("@fontsource-variable/playpen-sans-arabic", "Playpen Sans Arabic", ["arabic"]),
);
