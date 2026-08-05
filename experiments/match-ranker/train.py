"""训练一个 XGBoost 排序模型来评估 music2bb 候选视频。

用法：
    python train.py
    python train.py --input data/ranker_samples.tsv
"""

import argparse
import os
import sys

import numpy as np
import pandas as pd
from sklearn.metrics import accuracy_score, ndcg_score
from sklearn.model_selection import train_test_split
from xgboost import XGBClassifier


FEATURE_COLUMNS = [
    "title_score",
    "artist_score",
    "quality_score",
    "official_score",
    "pop_score",
    "up_score",
]


def generate_example_data(n_samples: int = 500, seed: int = 42) -> pd.DataFrame:
    """生成随机示例数据，仅用于在没有真实数据时验证流程。"""
    rng = np.random.default_rng(seed)
    data = []
    for _ in range(n_samples):
        title = rng.integers(0, 101)
        artist = rng.integers(0, 101)
        quality = rng.integers(1, 6) * 20  # 20, 40, 60, 80, 100
        official = rng.integers(0, 2) * 100
        pop = rng.integers(0, 101)
        up = rng.integers(0, 101)

        # 模拟一个简单规则：标题和歌手都高，更容易被选中
        score = (
            title * 0.4
            + artist * 0.25
            + quality * 0.1
            + official * 0.1
            + pop * 0.1
            + up * 0.05
        )
        selected = 1 if score + rng.normal(0, 8) > 60 else 0

        data.append(
            {
                "query": "示例查询",
                "video_bvid": f"BV{_:06d}",
                "title_score": title,
                "artist_score": artist,
                "quality_score": quality,
                "official_score": official,
                "pop_score": pop,
                "up_score": up,
                "selected": selected,
            }
        )
    return pd.DataFrame(data)


def load_data(path: str | None) -> pd.DataFrame:
    """加载 TSV 数据，如果没有提供路径则生成示例数据。"""
    if path is None:
        print("未提供数据，使用随机示例数据...")
        return generate_example_data()

    if not os.path.exists(path):
        print(f"错误：找不到数据文件 {path}", file=sys.stderr)
        sys.exit(1)

    df = pd.read_csv(path, sep="\t")
    missing = set(FEATURE_COLUMNS + ["selected"]) - set(df.columns)
    if missing:
        print(f"错误：数据文件缺少列 {missing}", file=sys.stderr)
        sys.exit(1)
    return df


def evaluate_by_query(df: pd.DataFrame, model: XGBClassifier) -> dict:
    """按 query 分组计算 Top-1 准确率和平均 NDCG@3。"""
    if "query" not in df.columns:
        return {}

    top1_correct = 0
    top1_total = 0
    ndcg_scores = []

    for _, group in df.groupby("query"):
        if len(group) < 2:
            continue
        X = group[FEATURE_COLUMNS].values
        y_true = group["selected"].values
        y_score = model.predict_proba(X)[:, 1]

        # Top-1：预测概率最高的候选是否就是用户选中的
        best_idx = np.argmax(y_score)
        if y_true[best_idx] == 1:
            top1_correct += 1
        top1_total += 1

        # NDCG@3
        if sum(y_true) > 0:
            ndcg_scores.append(ndcg_score([y_true], [y_score], k=3))

    return {
        "top1_acc": top1_correct / top1_total if top1_total else 0.0,
        "ndcg3_mean": float(np.mean(ndcg_scores)) if ndcg_scores else 0.0,
    }


def main():
    parser = argparse.ArgumentParser(description="训练 music2bb 候选排序模型")
    parser.add_argument(
        "--input",
        default=None,
        help="训练数据 TSV 路径（不提供则使用示例数据）",
    )
    parser.add_argument(
        "--model-out",
        default="model/ranker.json",
        help="模型输出路径",
    )
    args = parser.parse_args()

    df = load_data(args.input)
    print(f"样本数：{len(df)}，正例数：{df['selected'].sum()}")

    X = df[FEATURE_COLUMNS]
    y = df["selected"]

    X_train, X_test, y_train, y_test = train_test_split(
        X, y, test_size=0.2, random_state=42, stratify=y
    )

    model = XGBClassifier(
        n_estimators=100,
        max_depth=4,
        learning_rate=0.1,
        subsample=0.8,
        colsample_bytree=0.8,
        eval_metric="logloss",
        random_state=42,
    )
    model.fit(X_train, y_train)

    y_pred = model.predict(X_test)
    print(f"测试集准确率：{accuracy_score(y_test, y_pred):.4f}")

    # 按 query 评估排序质量（仅真实数据有意义，示例数据 query 都是同一个）
    test_df = X_test.copy()
    test_df["selected"] = y_test.values
    if "query" in df.columns:
        test_df["query"] = df.loc[X_test.index, "query"].values
    ranking_metrics = evaluate_by_query(test_df, model)
    if ranking_metrics:
        print(f"Top-1 准确率：{ranking_metrics['top1_acc']:.4f}")
        print(f"NDCG@3 均值：{ranking_metrics['ndcg3_mean']:.4f}")

    print("\n特征重要性：")
    importance = sorted(
        zip(FEATURE_COLUMNS, model.feature_importances_),
        key=lambda x: x[1],
        reverse=True,
    )
    for name, score in importance:
        print(f"  {name:15s} {score:.4f}")

    os.makedirs(os.path.dirname(args.model_out) or ".", exist_ok=True)
    model.save_model(args.model_out)
    print(f"\n模型已保存：{args.model_out}")


if __name__ == "__main__":
    main()
