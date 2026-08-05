"""把训练好的 XGBoost 模型导出为 ONNX，供 Go 端推理。

这个脚本默认不安装依赖（requirements.txt 里被注释掉了），
只有确定要走 ONNX 推理路线时才需要启用。

用法：
    python export_onnx.py --input data/ranker_samples.tsv --output model/ranker.onnx
"""

import argparse
import os

import numpy as np
from skl2onnx import convert_xgboost
from skl2onnx.common.data_types import FloatTensorType
from xgboost import XGBClassifier

from train import FEATURE_COLUMNS, load_data


def main():
    parser = argparse.ArgumentParser(description="导出 XGBoost 模型为 ONNX")
    parser.add_argument("--input", required=True, help="训练数据 TSV 路径")
    parser.add_argument("--output", default="model/ranker.onnx", help="ONNX 输出路径")
    args = parser.parse_args()

    try:
        import onnx
    except ImportError as exc:
        raise ImportError(
            "请先安装 ONNX 导出依赖：pip install onnx onnxruntime skl2onnx"
        ) from exc

    df = load_data(args.input)
    X = df[FEATURE_COLUMNS].astype(np.float32)
    y = df["selected"]

    model = XGBClassifier(
        n_estimators=100,
        max_depth=4,
        learning_rate=0.1,
        eval_metric="logloss",
        random_state=42,
    )
    model.fit(X, y)

    initial_type = [("input", FloatTensorType([None, len(FEATURE_COLUMNS)]))]
    onnx_model = convert_xgboost(model, initial_types=initial_type)

    os.makedirs(os.path.dirname(args.output) or ".", exist_ok=True)
    with open(args.output, "wb") as f:
        f.write(onnx_model.SerializeToString())

    print(f"ONNX 模型已保存：{args.output}")
    print(f"输入特征顺序：{FEATURE_COLUMNS}")


if __name__ == "__main__":
    main()
