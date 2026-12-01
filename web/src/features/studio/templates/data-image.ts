/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { StudioTemplate } from '../types'

type ImageEntry = Pick<
  StudioTemplate,
  | 'id'
  | 'category'
  | 'title'
  | 'description'
  | 'prompt'
  | 'ratio'
  | 'materials'
  | 'cover'
  | 'recommended'
  | 'publishedAt'
>

const PRODUCT_PHOTO = 'A photo of your product on a plain background'
const SELLING_POINTS = 'Your product name and selling points'
const EVENT_COPY = 'The headline, date and place of your event'
const CHARACTER = 'A short description of your character'
const PORTRAIT = 'A portrait photo you have the right to use'
const BRAND = 'Your brand name and what the brand does'
const TOPIC = 'The topic you want to explain'

const ENTRIES: ImageEntry[] = [
  {
    id: 'image-ecommerce-white-studio',
    category: 'ecommerce',
    title: 'Clean white product shot',
    description: 'A marketplace-ready main image on a pure white background.',
    prompt:
      '将参考图中的商品置于纯白无缝背景中央，柔和的顶部主光加两侧补光，商品边缘清晰，底部保留自然的浅色接触阴影，颜色还原准确，无文字无水印，电商主图构图。',
    ratio: '1:1',
    materials: [PRODUCT_PHOTO],
    cover: ['#e2e8f0', '#94a3b8'],
    recommended: 98,
    publishedAt: '2026-11-20',
  },
  {
    id: 'image-ecommerce-lifestyle-scene',
    category: 'ecommerce',
    title: 'Lifestyle scene for a product',
    description: 'Places your product in a warm everyday setting.',
    prompt:
      '把参考图中的商品放在原木桌面上，背景是晨光透过纱帘的客厅一角，旁边有一杯咖啡和翻开的书，浅景深，暖色调，商品是画面焦点，真实摄影质感。',
    ratio: '4:3',
    materials: [PRODUCT_PHOTO],
    cover: ['#fde68a', '#f59e0b'],
    recommended: 90,
    publishedAt: '2026-11-12',
  },
  {
    id: 'image-ecommerce-detail-closeup',
    category: 'ecommerce',
    title: 'Material and detail close-up',
    description: 'A macro view that shows texture and workmanship.',
    prompt:
      '商品局部微距特写，突出材质纹理与做工细节，侧逆光勾勒出表面的起伏，背景为干净的浅灰渐变，画面锐利，留出右侧三分之一的空白用于后期加卖点文字。',
    ratio: '3:4',
    materials: [PRODUCT_PHOTO],
    cover: ['#cbd5e1', '#475569'],
    recommended: 74,
    publishedAt: '2026-10-28',
  },
  {
    id: 'image-ecommerce-gift-set',
    category: 'ecommerce',
    title: 'Festive gift set display',
    description: 'A seasonal arrangement for bundles and gift boxes.',
    prompt:
      '节日礼盒俯拍陈列，商品摆放在红色丝绒布上，周围点缀金色丝带、松枝和小彩灯，光线温暖有层次，构图饱满但主体突出，喜庆而不杂乱。',
    ratio: '1:1',
    materials: [PRODUCT_PHOTO, SELLING_POINTS],
    cover: ['#fecaca', '#dc2626'],
    recommended: 66,
    publishedAt: '2026-11-25',
  },
  {
    id: 'image-marketing-launch-poster',
    category: 'marketing',
    title: 'New arrival launch poster',
    description: 'A bold vertical poster announcing a new product.',
    prompt:
      '新品上市竖版海报，主体商品位于画面中央并略微仰拍，背景是由深到浅的蓝紫渐变和流动的光带，上方留出标题区域，下方留出按钮与二维码区域，现代、有科技感。',
    ratio: '3:4',
    materials: [PRODUCT_PHOTO, SELLING_POINTS],
    cover: ['#a5b4fc', '#4f46e5'],
    recommended: 95,
    publishedAt: '2026-11-22',
  },
  {
    id: 'image-marketing-sale-banner',
    category: 'marketing',
    title: 'Seasonal sale banner',
    description: 'A wide banner for a limited-time promotion.',
    prompt:
      '限时促销横幅，左侧是堆叠的礼盒与飘落的彩带，右侧留出大面积纯色区域放置折扣信息，主色为活力橙与奶油白，扁平与立体结合的插画风格，节奏轻快。',
    ratio: '16:9',
    materials: [SELLING_POINTS],
    cover: ['#fed7aa', '#ea580c'],
    recommended: 88,
    publishedAt: '2026-11-18',
  },
  {
    id: 'image-marketing-event-invite',
    category: 'marketing',
    title: 'Event invitation poster',
    description: 'An elegant invitation for a launch or a meetup.',
    prompt:
      '活动邀请函海报，深墨绿色背景配烫金线条装饰，中央留出活动标题位置，下方留出时间与地点信息栏，四角有简洁的几何纹样，高级、克制、有仪式感。',
    ratio: '9:16',
    materials: [EVENT_COPY],
    cover: ['#a7f3d0', '#047857'],
    recommended: 71,
    publishedAt: '2026-10-30',
  },
  {
    id: 'image-marketing-social-cover',
    category: 'marketing',
    title: 'Social post cover',
    description: 'An eye-catching cover for a social media post.',
    prompt:
      '社交平台笔记封面，明亮的糖果色背景，中间是一组与主题相关的立体小物件，上方三分之一留白用于大标题，整体干净、年轻、吸引点击。',
    ratio: '3:4',
    materials: [TOPIC],
    cover: ['#fbcfe8', '#db2777'],
    recommended: 63,
    publishedAt: '2026-11-05',
  },
  {
    id: 'image-drama-character-sheet',
    category: 'drama',
    title: 'Character reference sheet',
    description: 'Front, side and back views of one character.',
    prompt:
      '角色设定三视图：同一角色的正面、侧面、背面全身站姿并排展示，服装与发型保持完全一致，纯浅灰背景，线条清晰，漫画赛璐璐上色，旁边附三个表情头像。',
    ratio: '16:9',
    materials: [CHARACTER],
    cover: ['#ddd6fe', '#7c3aed'],
    recommended: 93,
    publishedAt: '2026-11-21',
  },
  {
    id: 'image-drama-storyboard-frame',
    category: 'drama',
    title: 'Cinematic storyboard frame',
    description: 'One key frame with film-like lighting and framing.',
    prompt:
      '电影感分镜画面：雨夜的城市天台，主角背对镜头望向远处的霓虹，中景，低机位，冷蓝色环境光与一束暖色侧光形成对比，画面有颗粒感，宽银幕构图。',
    ratio: '16:9',
    materials: [CHARACTER],
    cover: ['#93c5fd', '#1e3a8a'],
    recommended: 86,
    publishedAt: '2026-11-15',
  },
  {
    id: 'image-drama-episode-cover',
    category: 'drama',
    title: 'Short drama episode cover',
    description: 'A vertical cover with two leads and a title area.',
    prompt:
      '短剧竖版封面，男女主角一前一后站立，眼神有戏剧张力，背景是虚化的都市夜景，顶部留出剧名位置，底部留出集数与标语位置，色调浓郁，对比强烈。',
    ratio: '9:16',
    materials: [CHARACTER],
    cover: ['#fda4af', '#9f1239'],
    recommended: 79,
    publishedAt: '2026-11-08',
  },
  {
    id: 'image-drama-scene-concept',
    category: 'drama',
    title: 'Scene concept art',
    description: 'An establishing view of a story location.',
    prompt:
      '场景概念图：古风小镇的清晨集市，青石板路被雨水打湿，两侧是挂着灯笼的木质店铺，远处有薄雾笼罩的山影，光线从街道尽头斜射进来，氛围宁静。',
    ratio: '16:9',
    materials: [],
    cover: ['#bbf7d0', '#166534'],
    recommended: 60,
    publishedAt: '2026-10-22',
  },
  {
    id: 'image-anime-portrait',
    category: 'anime',
    title: 'Anime-style portrait',
    description: 'A soft, luminous bust portrait of a character.',
    prompt:
      '动漫风格半身肖像，角色微微侧头看向镜头，发丝被逆光照亮，眼睛有细腻的高光，背景是傍晚的天空与飘动的云，色彩清透，线条干净。',
    ratio: '3:4',
    materials: [CHARACTER],
    cover: ['#bae6fd', '#0284c7'],
    recommended: 92,
    publishedAt: '2026-11-19',
  },
  {
    id: 'image-anime-chibi-stickers',
    category: 'anime',
    title: 'Chibi sticker set',
    description: 'Nine cute expressions of one character on a grid.',
    prompt:
      'Q版表情包九宫格：同一角色的九种表情与动作，包括开心、惊讶、委屈、比心、打招呼等，二头身比例，粗描边，纯白背景，每格之间留有间距。',
    ratio: '1:1',
    materials: [CHARACTER],
    cover: ['#fef08a', '#ca8a04'],
    recommended: 84,
    publishedAt: '2026-11-10',
  },
  {
    id: 'image-anime-fantasy-landscape',
    category: 'anime',
    title: 'Fantasy landscape illustration',
    description: 'A wide painted view of an imaginary world.',
    prompt:
      '幻想风景插画：漂浮在云海之上的群岛，岛上有发光的巨树和瀑布，远处飞过一群白鸟，天空是从金色过渡到青色的晚霞，厚涂质感，细节丰富。',
    ratio: '16:9',
    materials: [],
    cover: ['#99f6e4', '#0f766e'],
    recommended: 77,
    publishedAt: '2026-10-26',
  },
  {
    id: 'image-anime-ink-style',
    category: 'anime',
    title: 'Ink wash illustration',
    description: 'A character rendered with brush and ink textures.',
    prompt:
      '水墨风插画：一位持伞的旅人站在竹林小径上，墨色浓淡相宜，留白充足，仅在伞面点缀一抹朱红，笔触有飞白效果，宣纸纹理可见。',
    ratio: '3:4',
    materials: [],
    cover: ['#e7e5e4', '#44403c'],
    recommended: 58,
    publishedAt: '2026-10-18',
  },
  {
    id: 'image-photography-business-headshot',
    category: 'photography',
    title: 'Professional headshot',
    description: 'A polished portrait for a profile or a résumé.',
    prompt:
      '根据参考照片生成职业形象照，保持人物五官与发型不变，换上合身的深色西装，浅灰色影棚背景，柔光箱正面打光，表情自然自信，胸部以上构图。',
    ratio: '3:4',
    materials: [PORTRAIT],
    cover: ['#d1d5db', '#374151'],
    recommended: 96,
    publishedAt: '2026-11-23',
  },
  {
    id: 'image-photography-film-street',
    category: 'photography',
    title: 'Film-look street portrait',
    description: 'A candid portrait with the tones of colour film.',
    prompt:
      '胶片质感街头人像，人物走在午后的老街上回头微笑，阳光在墙面投下斑驳树影，色彩偏暖并带轻微褪色感，可见胶片颗粒，35mm 镜头视角。',
    ratio: '3:4',
    materials: [PORTRAIT],
    cover: ['#fcd34d', '#b45309'],
    recommended: 82,
    publishedAt: '2026-11-11',
  },
  {
    id: 'image-photography-golden-hour',
    category: 'photography',
    title: 'Golden hour outdoor portrait',
    description: 'Backlit portrait in a field at sunset.',
    prompt:
      '日落时分的户外写真，人物站在芦苇丛中，逆光让发丝和轮廓泛起金边，背景是柔和虚化的夕阳，肤色通透，氛围温柔，85mm 大光圈效果。',
    ratio: '4:3',
    materials: [PORTRAIT],
    cover: ['#fdba74', '#c2410c'],
    recommended: 73,
    publishedAt: '2026-10-29',
  },
  {
    id: 'image-photography-monochrome',
    category: 'photography',
    title: 'Black and white studio portrait',
    description: 'A dramatic monochrome portrait with hard light.',
    prompt:
      '黑白影棚肖像，单侧硬光在面部形成清晰的明暗分界，背景纯黑，人物目光坚定地看向镜头外，皮肤纹理真实，对比度高，画面沉静有力量。',
    ratio: '1:1',
    materials: [PORTRAIT],
    cover: ['#a3a3a3', '#171717'],
    recommended: 61,
    publishedAt: '2026-10-20',
  },
  {
    id: 'image-logo-minimal-mark',
    category: 'logo',
    title: 'Minimal symbol logo',
    description: 'A simple geometric mark that works at any size.',
    prompt:
      '极简图形标志设计：用两到三个基础几何形状组合出一个能代表品牌含义的符号，单色，线条粗细一致，纯白背景居中展示，无多余装饰，适合缩小到很小尺寸使用。',
    ratio: '1:1',
    materials: [BRAND],
    cover: ['#e5e7eb', '#111827'],
    recommended: 91,
    publishedAt: '2026-11-17',
  },
  {
    id: 'image-logo-mascot',
    category: 'logo',
    title: 'Friendly mascot logo',
    description: 'A rounded cartoon mascot for an approachable brand.',
    prompt:
      '品牌吉祥物标志：一只圆润可爱的小动物形象，表情友好，造型简洁到可以用三种颜色完成，粗线条描边，纯色背景，正面与四分之三侧面各一个版本。',
    ratio: '1:1',
    materials: [BRAND],
    cover: ['#bfdbfe', '#2563eb'],
    recommended: 80,
    publishedAt: '2026-11-06',
  },
  {
    id: 'image-logo-badge',
    category: 'logo',
    title: 'Vintage badge logo',
    description: 'A round emblem in a retro craft style.',
    prompt:
      '复古徽章式标志：圆形外框内有一个与行业相关的图案，上下弧形区域留给品牌名称与创立年份，双色印刷效果，略带做旧纹理，手工感强。',
    ratio: '1:1',
    materials: [BRAND],
    cover: ['#d6d3d1', '#78350f'],
    recommended: 68,
    publishedAt: '2026-10-25',
  },
  {
    id: 'image-logo-app-icon',
    category: 'logo',
    title: 'App icon',
    description: 'A glossy rounded-square icon for an app.',
    prompt:
      '应用图标设计：圆角方形底板，中央是一个简洁的立体符号，底色为明亮的渐变，符号带有柔和的高光与投影，整体干净、现代，在小尺寸下仍易于辨认。',
    ratio: '1:1',
    materials: [BRAND],
    cover: ['#c4b5fd', '#6d28d9'],
    recommended: 57,
    publishedAt: '2026-10-16',
  },
  {
    id: 'image-education-infographic',
    category: 'education',
    title: 'Step-by-step infographic',
    description: 'A vertical chart that walks through a process.',
    prompt:
      '竖版流程信息图：自上而下四个步骤，每一步配一个扁平风格小图标和一块留给说明文字的空白区域，用箭头连接，配色统一为蓝白两色加一个强调色，版面整洁。',
    ratio: '9:16',
    materials: [TOPIC],
    cover: ['#bae6fd', '#0369a1'],
    recommended: 89,
    publishedAt: '2026-11-14',
  },
  {
    id: 'image-education-science-diagram',
    category: 'education',
    title: 'Science illustration',
    description: 'A clear cutaway drawing for a science lesson.',
    prompt:
      '科普剖面插图：用干净的矢量风格画出主题对象的内部结构，各部分用不同的柔和颜色区分，并用细引线指向留白的标注位置，背景为浅米色，适合放入课件。',
    ratio: '4:3',
    materials: [TOPIC],
    cover: ['#bbf7d0', '#15803d'],
    recommended: 76,
    publishedAt: '2026-11-02',
  },
  {
    id: 'image-education-history-scene',
    category: 'education',
    title: 'Historical scene illustration',
    description: 'A storybook picture that brings a period to life.',
    prompt:
      '历史场景绘本插图：描绘某一时期人们的日常生活场面，服饰与建筑符合时代特征，暖色调水彩质感，人物动作生动，画面信息丰富但主次分明。',
    ratio: '16:9',
    materials: [TOPIC],
    cover: ['#fde68a', '#92400e'],
    recommended: 65,
    publishedAt: '2026-10-24',
  },
  {
    id: 'image-education-slide-cover',
    category: 'education',
    title: 'Lesson slide cover',
    description: 'A tidy cover image for a course or a talk.',
    prompt:
      '课程封面图：左侧是与主题相关的简洁立体插画，右侧留出大面积空白放置课程标题与讲师信息，背景为柔和的浅色渐变，整体专业、清爽。',
    ratio: '16:9',
    materials: [TOPIC],
    cover: ['#e0e7ff', '#4338ca'],
    recommended: 55,
    publishedAt: '2026-10-14',
  },
]

export const IMAGE_TEMPLATES: StudioTemplate[] = ENTRIES.map((entry) => ({
  ...entry,
  kind: 'image',
  suitedModel: 'gpt-image',
  resolution: '1k',
  count: 1,
}))
