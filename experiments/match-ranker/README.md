# match-ranker 实验

这个目录用来验证：机器学习是否能让 `music2bb` 的 B 站视频排序比当前规则系统更准。

它是**独立孵化**的 Python 实验环境，不会被主项目的 Go 代码依赖，也不会被打包进 `music2bb` 发布包。

## 当前目标

1. 用历史人工选择数据训练一个轻量排序模型。
2. 和 `music2bb` 现有规则打分做对比。
3. 如果效果明显，再考虑把模型导出给 Go 端推理。

## 技术选型

- **传统机器学习**（不是 LLM）：用 XGBoost 做 learning-to-rank / 二分类。
- **训练语言**：Python（生态最成熟）。
- **未来推理**：可导出 ONNX，由 Go 端 `onnxruntime` 加载。

## 目录结构

```text
experiments/match-ranker/
├── README.md           # 本文件
├── requirements.txt    # Python 依赖
├── prepare_data.py     # 把原始决策数据转成特征 CSV
├── train.py            # 训练并评估模型
└── export_onnx.py      # 把训练好的模型导出为 ONNX（可选）
```

## 前置条件

- Python 3.11 或 3.12（推荐）。Python 3.14 可能还没有 XGBoost / ONNX 的预编译包。
- `pip` 包管理器。
- `venv` 虚拟环境支持。

> 如果你的系统只有 Python 3.14，建议先用 `pyenv` 安装 3.12，否则安装 `xgboost` 时可能找不到 wheel，需要从源码编译。

## 环境搭建

```bash
cd experiments/match-ranker
python3 -m venv .venv
source .venv/bin/activate        # Windows 用 .venv\Scripts\activate
pip install -r requirements.txt
```

## 数据格式

`music2bb` 目前还没有自动导出训练数据，你需要先修改主程序，把每次转换的候选和人工决定写入一个文件。期望格式是 TSV：

```tsv
query	video_bvid	video_title	uploader	is_official	is_verified	title_score	artist_score	quality_score	pop_score	up_score	selected
```

示例（`selected=1` 表示用户最终选了这个候选）：

```tsv
query	video_bvid	video_title	uploader	is_official	is_verified	title_score	artist_score	quality_score	pop_score	up_score	selected
七里香 周杰伦	BV1xx1	七里香 官方MV	JayChou	1	1	95	100	80	90	80	1
七里香 周杰伦	BV1xx2	七里香 翻唱 cover	路人甲	0	0	70	30	50	20	10	0
```

## 运行实验

### 1. 用示例数据快速验证

还没接真实数据时，可以直接跑：

```bash
python train.py
```

这会生成随机示例数据，训练一个 XGBoost 模型，并打印准确率与特征重要性。

### 2. 接真实数据

把 `music2bb` 输出的训练文件命名为 `data/ranker_samples.tsv`，然后：

```bash
mkdir -p data
# 把你的 TSV 放到 data/ranker_samples.tsv
python train.py --input data/ranker_samples.tsv
```

### 3. 导出 ONNX（可选）

如果模型效果好，想给 Go 推理：

```bash
python export_onnx.py --input data/ranker_samples.tsv --output model/ranker.onnx
```

## 评估指标

目前主要关注：

- **NDCG@k**：排序质量，看正确候选有没有被排到前面。
- **Top-1 准确率**：第一个候选就是用户选择的概率。
- **特征重要性**：看哪些特征真正在起作用，避免模型乱拟合。

## 注意事项

- 这只是实验代码，**不要提交训练数据或模型文件**到 Git。
- `data/` 和 `model/` 已加入顶层 `.gitignore`（如果还没加，请手动加）。
- 当前规则系统是底线，ML 模型只作为可选 reranker。

## 后续计划

1. 在 `music2bb` 主程序里加 `--export-ranker-data` 开关，自动输出训练样本。
2. 收集 1000 条以上真实样本。
3. 比较规则 baseline 和 ML 模型的 Top-1 / NDCG。
4. 如果 ML 稳定胜出，再设计 Go 端推理方案（ONNX 或自定义格式）。
