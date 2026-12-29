FROM python:3.12-slim AS models

RUN pip install --no-cache-dir huggingface_hub
COPY download_models.py /download_models.py
RUN python /download_models.py


FROM python:3.12-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends libgomp1 \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY app.py .
COPY --from=models /models /app/models

ENV PORT=7860 \
    MODEL_THREADS=2

EXPOSE 7860
CMD ["python", "app.py"]
