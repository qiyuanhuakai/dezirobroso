package pilot

import "fmt"

const (
	outline = "#233837"
	hair    = "#324e4b"
	litHair = "#53766b"
	skin    = "#edb694"
	shadow  = "#c77c67"

	faceCenter = 260
	eyeOffset  = 44
	eyeHeight  = 262
)

func portrait() Revision {
	return Revision{
		ID: "r001", Width: Width, Height: Height, Profile: RenderProfile,
		Brief: Brief{
			Title:  "守潮人",
			Prompt: "原创正面头像连颈部和简洁高领，神情平和。短墨绿发，长刘海掠过画面右眉。画面左侧露耳，挂单只琥珀坠饰。双眼完整，线条清楚，暖肤色以有限的块面明暗塑形。用海玻璃色圆形衬底留出呼吸感。",
			Anchors: map[string][2]int{
				"crown": {253, 79}, "left_eye": {faceCenter - eyeOffset, eyeHeight},
				"right_eye": {faceCenter + eyeOffset, eyeHeight}, "nose": {faceCenter, 300},
				"mouth": {faceCenter, 329}, "chin": {faceCenter, 378},
				"pendant": {145, 339}, "collar": {260, 437},
			},
			Guides: []Guide{
				{Path: ellipse(255, 270, 217, 217), Stroke: 0.9},
				{Path: ellipse(faceCenter, 225, 101, 153), Stroke: 1.8},
				{Path: "M 259 94 L 261 94 L 261 378 L 259 378 Z"},
				{Path: "M 156 261 L 364 261 L 364 263 L 156 263 Z"},
				{Path: "M 176 450 Q 250 418 346 442 Q 252 423 176 453 Z"},
			},
		},
		Shapes: map[string]Shape{
			"back-hair":      {Path: "M 154 125 C 180 83 242 66 293 82 C 350 83 385 124 392 183 C 399 224 380 254 385 298 C 387 336 394 359 406 377 C 378 380 361 371 346 361 C 353 381 360 393 368 403 C 327 403 292 390 271 374 C 227 414 168 418 118 392 C 149 376 157 346 143 314 C 125 273 118 217 125 175 C 129 150 140 135 154 125 Z"},
			"coat":           {Path: "M 76 528 C 87 484 107 460 153 448 L 210 428 L 304 420 L 363 438 C 406 448 435 467 447 528 Z"},
			"neck":           {Path: "M 222 345 L 298 345 C 298 376 303 397 322 422 C 307 446 285 464 260 464 C 235 464 213 446 198 422 C 217 397 222 376 222 345 Z"},
			"ear":            {Path: "M 170 257 C 160 239 140 240 132 252 C 123 268 132 294 145 306 C 153 313 165 311 171 300 C 177 288 177 269 170 257 Z"},
			"face":           {Path: "M 160 211 C 163 158 205 127 260 127 C 315 127 357 158 360 211 C 361 237 362 266 356 289 C 352 311 342 330 325 346 C 309 360 287 378 260 378 C 233 378 211 360 195 346 C 178 330 168 311 164 289 C 158 266 159 237 160 211 Z"},
			"left-eye":       {Path: eyeOpening(faceCenter-eyeOffset, 1)},
			"right-eye":      {Path: eyeOpening(faceCenter+eyeOffset, -1)},
			"collar":         {Path: "M 187 418 C 215 432 239 439 266 443 C 294 438 310 428 328 406 L 346 434 C 325 463 304 482 269 489 C 232 485 196 469 173 443 Z"},
			FringeShape:      makeFringe(57),
			FringeShadeShape: makeFringeShade(57),
		},
		Layers: []Layer{
			{ID: "backdrop", Name: "海玻璃色衬底", Marks: []Mark{
				paint("halo", Base, ellipse(255, 270, 217, 217), "#c8d9cd"),
				paint("halo-inset", Shade, ellipse(255, 270, 195, 195), "#d4e2d3"),
				paint("left-spark", Shade, "M 77 247 Q 84 247 88 233 Q 91 247 99 247 Q 91 250 88 262 Q 84 250 77 247 Z", "#f2eee0"),
				paint("right-spark", Shade, "M 420 194 Q 429 193 432 181 Q 435 193 444 194 Q 435 197 432 209 Q 429 197 420 194 Z", "#f2eee0"),
				paint("right-dot", Shade, ellipse(410, 220, 3, 3), "#f2eee0"),
			}},
			{ID: "back-hair", Name: "后发", Marks: []Mark{
				fill("back-hair-fill", "back-hair", "#263c3d"),
				clipped("back-hair-lock", "back-hair", "M 125 206 C 147 266 158 299 163 329 C 168 358 160 372 148 386 C 177 375 191 344 180 309 C 169 274 154 239 154 195 Z", litHair),
				clipped("back-hair-edge", "back-hair", "M 367 258 C 354 301 357 341 380 370 C 367 323 379 273 388 245 Z", litHair),
				contour("back-hair-line", "back-hair", 2.8),
			}},
			{ID: "coat", Name: "衣身", Marks: []Mark{
				fill("coat-fill", "coat", "#56776e"),
				clipped("coat-shadow", "coat", "M 203 430 C 233 485 291 504 343 474 C 371 458 404 468 447 502 L 456 543 L 223 541 Z", "#3c5a55"),
				clipped("left-fold", "coat", "M 109 522 Q 137 485 174 473 Q 154 486 142 515 Z", "#759389"),
				clipped("right-fold", "coat", "M 413 532 Q 395 490 363 477 Q 387 501 382 532 Z", "#6c8e80"),
				contour("coat-line", "coat", 2.8),
			}},
			{ID: "neck", Name: "颈部", Marks: []Mark{
				fill("neck-fill", "neck", skin),
				clipped("neck-shadow", "neck", "M 207 350 L 311 350 L 317 389 C 293 388 281 402 258 400 C 243 399 231 392 212 397 Z", shadow),
				contour("neck-line", "neck", 2.4),
			}},
			{ID: "ear", Name: "露出的耳朵", Marks: []Mark{
				fill("ear-fill", "ear", skin),
				clipped("ear-shadow", "ear", "M 135 268 C 136 252 151 251 161 269 C 153 267 147 272 148 280 C 152 285 151 292 145 293 C 139 287 136 279 135 268 Z", shadow),
				paint("ear-detail", Lineart, "M 135 269 C 135 256 142 251 151 254 C 143 254 138 260 138 270 Z", "#8e5d57"),
				contour("ear-line", "ear", 2.3),
			}},
			{ID: "face", Name: "脸部及被刘海遮住的额头", Marks: []Mark{
				fill("face-fill", "face", skin),
				clipped("face-shadow", "face", "M 141 178 L 221 140 C 194 180 176 224 178 265 C 180 309 203 342 225 357 C 239 367 251 372 268 371 C 292 370 314 351 331 337 C 348 324 359 306 370 284 L 385 410 L 144 412 Z", "#dfa58c"),
				clipped("temple-shadow", "face", "M 183 148 C 229 160 287 155 354 163 L 381 217 C 346 201 307 200 273 203 C 233 205 202 215 166 236 Z", "#dfa58c"),
				paint("cheek-light", Shade, "M 302 290 C 312 284 333 283 342 288 C 339 295 325 299 313 299 C 307 298 304 295 302 290 Z", "#f0be9b"),
				paint("cheek-left", Shade, "M 188 289 C 199 284 215 284 226 290 C 221 296 209 298 200 297 C 194 296 190 294 188 289 Z", "#e5a58d"),
				contour("face-line", "face", 2.6),
				paint("brow-left", Lineart, eyebrow(faceCenter-eyeOffset, 1), "#42514a"),
				paint("brow-right", Lineart, eyebrow(faceCenter+eyeOffset, -1), "#42514a"),
				paint("nose-shade", Shade, "M 257 273 C 256 283 253 291 247 298 C 245 302 248 305 253 305 C 256 307 263 309 267 305 C 273 305 275 302 272 299 C 269 301 265 302 261 301 C 256 301 254 298 256 293 C 259 285 259 279 257 273 Z", "#dfa089"),
				paint("nose-line", Lineart, "M 248 302 C 250 300 254 301 256 303 C 254 304 249 304 248 302 Z M 264 303 C 266 301 270 300 272 302 C 271 304 266 304 264 303 Z", "#b07867"),
				paint("mouth-light", Shade, "M 235 327 C 245 327 253 320 260 324 C 267 320 275 327 285 327 C 277 334 270 338 260 338 C 250 338 243 334 235 327 Z", "#dc9988"),
				paint("mouth-line", Lineart, "M 235 327 C 244 329 253 325 260 328 C 267 325 276 329 285 327 C 280 331 268 329 260 331 C 252 329 240 331 235 327 Z", "#936057"),
				paint("chin-light", Shade, "M 245 357 C 252 355 268 355 275 357 C 270 362 250 362 245 357 Z", "#f1bf9e"),
				paint("freckle-a", Shade, ellipse(317, 290, 1.4, 1.1), "#bb816c"),
				paint("freckle-b", Shade, ellipse(324, 287, 1.25, 1.0), "#bb816c"),
				paint("freckle-c", Shade, ellipse(331, 289, 1.0, 0.9), "#bb816c"),
			}},
			eye("left-eye", "画面左眼", faceCenter-eyeOffset, 1),
			eye("right-eye", "画面右眼", faceCenter+eyeOffset, -1),
			{ID: "fringe", Name: "前发与刘海", Marks: []Mark{
				fill("fringe-fill", FringeShape, hair),
				clipped("fringe-crown-light", FringeShape, "M 127 196 C 161 128 231 99 304 118 C 333 127 367 151 376 181 C 349 156 313 150 286 145 C 225 136 180 154 138 208 Z", litHair),
				clipped("fringe-side-shadow", FringeShape, "M 145 231 C 170 207 182 199 214 186 C 181 224 169 253 157 289 L 135 302 Z", "#293f40"),
				{ID: "fringe-tip-shadow", Stage: Shade, Source: FringeShadeShape, Clip: FringeShape, Color: "#263f41"},
				clipped("fringe-ribbon", FringeShape, "M 225 135 C 252 128 278 127 308 139 Q 319 145 326 153 C 298 141 266 138 225 142 Z", "#6f9683"),
				clipped("fringe-part-line", FringeShape, "M 232 155 C 233 177 249 203 286 220 C 252 209 230 191 226 164 Z", "#233837"),
				clipped("fringe-sweep-line", FringeShape, "M 150 232 C 173 197 195 178 221 167 C 194 182 177 207 163 236 L 153 252 Z", "#263d3c"),
				contour("fringe-line", FringeShape, 2.7),
			}},
			{ID: "pendant", Name: "单侧琥珀耳坠", Marks: []Mark{
				paint("hook", Lineart, "M 142 291 C 148 291 151 297 149 302 L 146 324 L 142 324 L 145 303 C 146 299 145 296 141 296 Z", "#6c5143"),
				paint("stud", Shade, ellipse(141, 294, 3.5, 3.5), "#f4c177"),
				paint("pendant-line", Lineart, "M 145 317 L 159 339 L 143 360 L 131 339 Z", "#57463c"),
				paint("pendant-fill", Base, "M 145 321 L 156 339 L 143 356 L 134 339 Z", "#d89852"),
				paint("pendant-light", Shade, "M 145 322 L 147 339 L 135 339 Z", "#ffe0a1"),
				paint("pendant-shadow", Shade, "M 147 339 L 155 339 L 143 355 Z", "#ac623f"),
			}},
			{ID: "collar", Name: "高领", Marks: []Mark{
				fill("collar-fill", "collar", "#d1c19c"),
				clipped("collar-shadow", "collar", "M 174 442 C 209 451 237 460 266 467 C 297 459 322 445 340 422 L 351 443 L 270 500 Z", "#a7a283"),
				contour("collar-line", "collar", 2.3),
				paint("collar-seam", Lineart, "M 265 444 L 269 444 L 272 485 L 269 488 Z", "#777d68"),
				paint("clasp", Shade, ellipse(270, 466, 4, 4), "#efd097"),
			}},
		},
	}
}

func makeFringe(length int) Shape {
	// The crown and sideburn are held while the middle and right tips move.
	path := fmt.Sprintf("M 135 148 C 160 92 211 73 262 80 C 314 77 357 105 377 145 C 391 169 398 204 386 235 C 368 225 351 208 340 192 C 342 %d 353 %d 363 %d C 307 %d 268 %d 237 166 C 232 197 205 216 183 229 C 171 241 166 260 162 281 C 141 260 137 237 142 217 Q 134 228 126 235 C 117 208 119 174 135 148 Z",
		174+length*2/3, 177+length, 185+length, 193+length, 185+length*2/3)
	return Shape{Path: path, Rule: FringeGenerator, Length: length}
}

func makeFringeShade(length int) Shape {
	return Shape{Path: fmt.Sprintf("M 259 182 C 278 %d 300 %d 345 %d C 316 %d 312 193 305 164 C 337 %d 363 223 390 223 L 391 265 L 254 265 Z",
		179+length*33/57, 181+length*53/57, 183+length, 187+length*30/57, 183+length*16/57)}
}

func eyeOpening(center, direction int) string {
	x := func(offset int) int { return center + direction*offset }
	return fmt.Sprintf("M %d 260 C %d 254 %d 251 %d 253 C %d 254 %d 258 %d 264 C %d 269 %d 271 %d 271 C %d 270 %d 267 %d 260 Z",
		x(-25), x(-19), x(-9), x(0), x(9), x(19), x(24), x(18), x(9), x(0), x(-9), x(-19), x(-25))
}

func eyebrow(center, direction int) string {
	x := func(offset int) int { return center + direction*offset }
	return fmt.Sprintf("M %d 239 C %d 233 %d 231 %d 232 C %d 232 %d 234 %d 237 Q %d 239 %d 240 C %d 236 %d 235 %d 238 Q %d 241 %d 239 Z",
		x(-27), x(-18), x(-9), x(0), x(10), x(17), x(22), x(24), x(22), x(10), x(-10), x(-26), x(-28), x(-27))
}

func eye(id, name string, center, direction int) Layer {
	x, y := float64(center), float64(eyeHeight)
	iris := ellipse(x, y, 9.4, 10.6)
	ax := func(offset int) int { return center + direction*offset }
	lash := fmt.Sprintf("M %d 257 Q %d 259 %d 258 C %d 251 %d 249 %d 252 C %d 253 %d 258 %d 264 C %d 260 %d 256 %d 255 C %d 253 %d 257 %d 262 Q %d 261 %d 257 Z",
		ax(-28), ax(-27), ax(-25), ax(-19), ax(-9), ax(0), ax(10), ax(19), ax(24),
		ax(18), ax(10), ax(0), ax(-9), ax(-19), ax(-25), ax(-27), ax(-28))
	return Layer{ID: id, Name: name, Marks: []Mark{
		fill(id+"-white", id, "#edddca"),
		{ID: id + "-iris", Stage: Base, Clip: id, Path: iris, Color: "#537a69"},
		{ID: id + "-iris-line", Stage: Lineart, Clip: id, Path: iris, Color: "#344d47", Stroke: 0.85},
		clipped(id+"-pupil", id, ellipse(x, y, 4.8, 6.4), "#263d3b"),
		clipped(id+"-light", id, ellipse(x-2.7, y-3.4, 2.2, 1.9), "#faf2db"),
		clipped(id+"-reflect", id, ellipse(x+4, y+5, 1.2, 0.85), "#a8bc92"),
		contour(id+"-line", id, 0.95),
		paint(id+"-lash", Lineart, lash, outline),
	}}
}

func paint(id string, stage Stage, path, color string) Mark {
	return Mark{ID: id, Stage: stage, Path: path, Color: color}
}

func fill(id, source, color string) Mark {
	return Mark{ID: id, Stage: Base, Source: source, Color: color}
}

func clipped(id, clip, path, color string) Mark {
	return Mark{ID: id, Stage: Shade, Clip: clip, Path: path, Color: color}
}

func contour(id, source string, stroke float32) Mark {
	return Mark{ID: id, Stage: Lineart, Source: source, Color: outline, Stroke: stroke}
}

func ellipse(x, y, rx, ry float64) string {
	dx, dy := rx*0.55228475, ry*0.55228475
	return fmt.Sprintf("M %.3f %.3f C %.3f %.3f %.3f %.3f %.3f %.3f C %.3f %.3f %.3f %.3f %.3f %.3f C %.3f %.3f %.3f %.3f %.3f %.3f C %.3f %.3f %.3f %.3f %.3f %.3f Z",
		x+rx, y, x+rx, y+dy, x+dx, y+ry, x, y+ry, x-dx, y+ry, x-rx, y+dy, x-rx, y,
		x-rx, y-dy, x-dx, y-ry, x, y-ry, x+dx, y-ry, x+rx, y-dy, x+rx, y)
}
